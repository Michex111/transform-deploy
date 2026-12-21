use bollard::{
    auth::DockerCredentials,
    models::{
        ContainerCreateBody, EndpointSettings, HostConfig, NetworkCreateRequest, NetworkingConfig, PortBinding,
        RestartPolicy, RestartPolicyNameEnum,
    },
    query_parameters::{
        CreateContainerOptionsBuilder, CreateImageOptionsBuilder, EventsOptionsBuilder, InspectContainerOptions,
        ListContainersOptionsBuilder, LogsOptionsBuilder, RemoveContainerOptionsBuilder,
        RenameContainerOptionsBuilder, StartContainerOptions, StatsOptionsBuilder, StopContainerOptions,
    },
    Docker,
};
use futures::{Stream, StreamExt};
use std::pin::Pin;
use tokio::io::AsyncWrite;
use std::collections::HashMap;

#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    #[error("not found: {0}")]
    NotFound(String),
    /// Something with the name we need exists and is not ours.
    #[error("{0}")]
    Foreign(String),
    #[error(transparent)]
    Api(#[from] bollard::errors::Error),
}

/// Held-aside name suffix during a deploy. App names are lowercase-only, so an
/// uppercase suffix can never collide with another app's container.
pub const PREV_SUFFIX: &str = "-PREV";
pub const LABEL_MANAGED: &str = "transform.managed";
pub const LABEL_APP: &str = "transform.app";
pub const LABEL_DEPLOY_ID: &str = "transform.deploy_id";
/// The names (never the values) of the container's secret env vars, comma separated, possibly empty. It
/// lets anything that reads this container's output know what to mask without waiting for a deploy to finish.
pub const LABEL_SECRET_KEYS: &str = "transform.secret_keys";

pub struct Container {
    pub id: String,
    pub state: String,
    pub image: String,
    /// Carries our `transform.managed=true` label. Anything else on the host
    /// is not ours to touch.
    pub managed: bool,
    /// Times Docker's restart policy has restarted it.
    pub restarts: u32,
}

/// A container this agent manages, found by label.
pub struct ManagedContainer {
    pub app: String,
    pub id: String,
    pub image: String,
    pub state: String,
}

pub struct DeploySpec {
    pub name: String,
    pub image: String,
    pub env: HashMap<String, String>,
    pub ports: Vec<(u16, u16)>, // (host, container)
    /// Address each port is bound to, in the order of `ports`; `None` = every interface.
    pub bind: Vec<Option<std::net::IpAddr>>,
    pub labels: HashMap<String, String>,
    pub limits: crate::isolation::Limits,
    /// Docker network to join (made by `ensure_network`); `None` = the default bridge.
    pub network: Option<String>,
    /// Name other containers on `network` reach this one by.
    pub alias: String,
    /// Replaces the image's default command; empty keeps it.
    pub command: Vec<String>,
    /// Volumes to mount, as (volume name, path inside the container).
    pub mounts: Vec<(String, String)>,
    /// What more than the usual is taken away (sandboxes).
    pub hardening: crate::isolation::Hardening,
}

/// What an exec writes, as `(is_stderr, bytes)`.
pub type ExecOutputStream = Pin<Box<dyn Stream<Item = Result<(bool, Vec<u8>), DockerError>> + Send>>;

/// A running exec: what it writes as `(is_stderr, bytes)`, and where its standard input goes.
pub struct ExecStreams {
    pub output: ExecOutputStream,
    pub input: Pin<Box<dyn AsyncWrite + Send>>,
}

#[derive(Clone)]
pub struct Engine {
    docker: Docker,
}

impl Engine {
    pub fn connect(socket: Option<&str>) -> Result<Self, DockerError> {
        let docker = match socket {
            Some(p) => Docker::connect_with_unix(p, 120, bollard::API_DEFAULT_VERSION)?,
            None => Docker::connect_with_local_defaults()?,
        };
        Ok(Self { docker })
    }

    pub async fn pull(&self, image: &str, creds: Option<DockerCredentials>) -> Result<(), DockerError> {
        let (repo, tag) = split_image(image);
        let builder = CreateImageOptionsBuilder::default().from_image(repo);
        // A reference pinned by digest names its own version: it takes no tag.
        let opts = match tag {
            Some(tag) => builder.tag(tag),
            None => builder,
        }
        .build();
        let mut pull = self.docker.create_image(Some(opts), None, creds);
        while let Some(item) = pull.next().await {
            item?;
        }
        Ok(())
    }

    /// Stops and removes `name` if it exists; a missing container is fine.
    pub async fn remove_if_exists(&self, name: &str) -> Result<(), DockerError> {
        match self.stop(name, true).await {
            Err(DockerError::NotFound(_)) => Ok(()),
            other => other,
        }
    }

    /// Creates and starts a container. The caller has already pulled the image
    /// and cleared the name.
    pub async fn create_and_start(&self, spec: DeploySpec) -> Result<String, DockerError> {
        let mut bindings = HashMap::new();
        let mut exposed = Vec::new();
        for (i, (host, cont)) in spec.ports.iter().enumerate() {
            let key = format!("{cont}/tcp");
            exposed.push(key.clone());
            let host_ip = spec.bind.get(i).copied().flatten().map(|ip| ip.to_string());
            bindings
                .entry(key)
                .or_insert_with(|| Some(Vec::new()))
                .get_or_insert_with(Vec::new)
                .push(PortBinding { host_ip, host_port: Some(host.to_string()) });
        }
        let networking_config = spec.network.as_ref().map(|net| NetworkingConfig {
            endpoints_config: Some(HashMap::from([(
                net.clone(),
                EndpointSettings { aliases: Some(vec![spec.alias.clone()]), ..Default::default() },
            )])),
        });
        let body = ContainerCreateBody {
            image: Some(spec.image.clone()),
            env: Some(spec.env.iter().map(|(k, v)| format!("{k}={v}")).collect()),
            exposed_ports: Some(exposed),
            cmd: if spec.command.is_empty() { None } else { Some(spec.command.clone()) },
            labels: Some(spec.labels),
            networking_config,
            host_config: Some(HostConfig {
                port_bindings: Some(bindings),
                mounts: (!spec.mounts.is_empty()).then(|| {
                    spec.mounts
                        .iter()
                        .map(|(name, target)| bollard::models::Mount {
                            target: Some(target.clone()),
                            source: Some(name.clone()),
                            typ: Some(bollard::models::MountType::VOLUME),
                            read_only: Some(false),
                            ..Default::default()
                        })
                        .collect()
                }),
                network_mode: spec.network.clone(),
                nano_cpus: spec.limits.nano_cpus,
                memory: spec.limits.memory,
                memory_swap: spec.limits.memory_swap,
                pids_limit: spec.limits.pids,
                // Whatever the image's user does, it cannot gain privileges through setuid or file capabilities,
                // and it never has the capabilities that only an attacker wants.
                security_opt: Some(vec!["no-new-privileges".to_string()]),
                cap_drop: Some(if spec.hardening.sandbox {
                    vec!["ALL".to_string()]
                } else {
                    crate::isolation::DROPPED_CAPS.iter().map(|c| (*c).to_string()).collect()
                }),
                cap_add: spec.hardening.sandbox.then(|| crate::isolation::SANDBOX_CAPS.iter().map(|c| (*c).to_string()).collect()),
                // A sandbox's code may leave processes behind; an init reaps them.
                init: spec.hardening.sandbox.then_some(true),
                runtime: spec.hardening.runtime.clone(),
                // Containers should survive agent and host restarts.
                restart_policy: Some(RestartPolicy {
                    name: Some(RestartPolicyNameEnum::UNLESS_STOPPED),
                    maximum_retry_count: None,
                }),
                ..Default::default()
            }),
            ..Default::default()
        };
        let create = self
            .docker
            .create_container(
                Some(CreateContainerOptionsBuilder::default().name(&spec.name).build()),
                body,
            )
            .await?;
        if let Err(e) = self.docker.start_container(&create.id, None).await {
            // Don't leave a created-but-dead container holding the name.
            let _ = self.remove_if_exists(&spec.name).await;
            return Err(e.into());
        }
        Ok(create.id)
    }

    /// Makes sure the network `name` exists and is ours. Two deploys racing to create it both succeed.
    pub async fn ensure_network(&self, name: &str) -> Result<(), DockerError> {
        use crate::isolation::LABEL_NETWORK;
        match self.docker.inspect_network(name, None).await {
            Ok(n) => return self.check_network(name, n),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => {}
            Err(e) => return Err(e.into()),
        }
        let req = NetworkCreateRequest {
            name: name.to_string(),
            driver: Some("bridge".into()),
            labels: Some(HashMap::from([(LABEL_MANAGED.to_string(), "true".to_string()), (LABEL_NETWORK.to_string(), name.to_string())])),
            // Containers on this network may talk to each other (one group, one trust domain), and
            // to the internet through NAT, but not to containers on any other network.
            ..Default::default()
        };
        match self.docker.create_network(req).await {
            Ok(_) => Ok(()),
            // Lost the race, or a same-named network appeared: verify what is there.
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 409, .. }) => {
                let n = self.docker.inspect_network(name, None).await?;
                self.check_network(name, n)
            }
            Err(e) => Err(e.into()),
        }
    }

    /// A network with our name that we did not make is not ours to put containers on.
    fn check_network(&self, name: &str, n: bollard::models::NetworkInspect) -> Result<(), DockerError> {
        let ours = n.labels.as_ref().and_then(|l| l.get(LABEL_MANAGED)).is_some_and(|v| v == "true");
        let sane = n.driver.as_deref() == Some("bridge") && n.internal != Some(true);
        if ours && sane {
            Ok(())
        } else {
            Err(DockerError::Foreign(format!("network {name} exists but is not a bridge network created by this agent; refusing to use it")))
        }
    }

    /// The values of the container's own secret env vars, from the key names it was labelled with.
    /// `None` when it carries no such label (made by an older agent).
    pub async fn secret_values(&self, name: &str) -> Result<Option<Vec<String>>, DockerError> {
        let r = match self.docker.inspect_container(name, None::<InspectContainerOptions>).await {
            Ok(r) => r,
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => {
                return Err(DockerError::NotFound(name.to_string()))
            }
            Err(e) => return Err(e.into()),
        };
        let Some(keys) = r.config.as_ref().and_then(|c| c.labels.as_ref()).and_then(|l| l.get(LABEL_SECRET_KEYS)).cloned() else {
            return Ok(None);
        };
        let env: HashMap<String, String> = r
            .config
            .and_then(|c| c.env)
            .unwrap_or_default()
            .into_iter()
            .filter_map(|kv| kv.split_once('=').map(|(k, v)| (k.to_string(), v.to_string())))
            .collect();
        Ok(Some(keys.split(',').filter(|k| !k.is_empty()).filter_map(|k| env.get(k).cloned()).collect()))
    }

    /// The container's environment as configured at creation.
    pub async fn env(&self, name: &str) -> Result<HashMap<String, String>, DockerError> {
        let r = match self.docker.inspect_container(name, None::<InspectContainerOptions>).await {
            Ok(r) => r,
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => {
                return Err(DockerError::NotFound(name.to_string()))
            }
            Err(e) => return Err(e.into()),
        };
        Ok(r.config
            .and_then(|c| c.env)
            .unwrap_or_default()
            .into_iter()
            .filter_map(|kv| kv.split_once('=').map(|(k, v)| (k.to_string(), v.to_string())))
            .collect())
    }

    /// One resource sample. Not `one_shot`: that mode leaves `precpu_stats`
    /// empty, and the previous-sample fields are what make a CPU% possible.
    /// Docker takes about a second to fill them in.
    pub async fn stats_once(&self, name: &str) -> Result<bollard::models::ContainerStatsResponse, DockerError> {
        let opts = StatsOptionsBuilder::default().stream(false).one_shot(false).build();
        let mut stream = self.docker.stats(name, Some(opts));
        match stream.next().await {
            Some(sample) => Ok(sample?),
            None => Err(DockerError::NotFound(name.to_string())),
        }
    }

    pub async fn rename(&self, from: &str, to: &str) -> Result<(), DockerError> {
        let opts = RenameContainerOptionsBuilder::default().name(to).build();
        Ok(self.docker.rename_container(from, opts).await?)
    }

    pub async fn start(&self, name: &str) -> Result<(), DockerError> {
        self.docker.start_container(name, None::<StartContainerOptions>).await?;
        Ok(())
    }

    /// The image's HEALTHCHECK verdict: "healthy", "unhealthy", "starting",
    /// or `None` when the image defines no healthcheck.
    pub async fn health_status(&self, name: &str) -> Result<Option<String>, DockerError> {
        let r = self.docker.inspect_container(name, None::<InspectContainerOptions>).await?;
        Ok(r.state
            .and_then(|s| s.health)
            .and_then(|h| h.status)
            .map(|s| s.to_string())
            .filter(|s| s != "none" && !s.is_empty()))
    }

    /// Last `lines` log lines, stdout and stderr merged, capped at ~8 KiB.
    pub async fn tail_logs(&self, name: &str, lines: u32) -> Result<String, DockerError> {
        let mut stream = std::pin::pin!(self.logs(name, false, lines, 0));
        let mut out = Vec::new();
        while let Some(chunk) = stream.next().await {
            out.extend_from_slice(&chunk?.1);
            if out.len() > 64 * 1024 {
                break;
            }
        }
        let text = String::from_utf8_lossy(&out).into_owned();
        let keep = 8 * 1024;
        Ok(if text.len() > keep {
            let mut cut = text.len() - keep;
            while !text.is_char_boundary(cut) {
                cut += 1;
            }
            text[cut..].to_string()
        } else {
            text
        })
    }

    /// Lifecycle events of managed containers from `since` (unix seconds) on, as Docker reports them.
    pub fn events(&self, since: i64) -> impl Stream<Item = Result<bollard::models::EventMessage, DockerError>> {
        let filters = HashMap::from([
            ("type".to_string(), vec!["container".to_string()]),
            ("label".to_string(), vec![format!("{LABEL_MANAGED}=true")]),
            (
                "event".to_string(),
                ["die", "oom", "kill", "start", "restart", "stop", "destroy", "health_status"].map(String::from).to_vec(),
            ),
        ]);
        let opts = EventsOptionsBuilder::default().since(&since.to_string()).filters(&filters).build();
        self.docker.events(Some(opts)).map(|r| r.map_err(DockerError::from))
    }

    /// Every container carrying our managed label, running or not.
    pub async fn list_managed(&self) -> Result<Vec<ManagedContainer>, DockerError> {
        let filters = HashMap::from([("label".to_string(), vec![format!("{LABEL_MANAGED}=true")])]);
        let opts = ListContainersOptionsBuilder::default().all(true).filters(&filters).build();
        let list = self.docker.list_containers(Some(opts)).await?;
        Ok(list
            .into_iter()
            .filter_map(|c| {
                // A container held aside during a deploy is not the live app.
                if c.names.iter().flatten().any(|n| n.ends_with(PREV_SUFFIX)) {
                    return None;
                }
                let labels = c.labels.unwrap_or_default();
                Some(ManagedContainer {
                    app: labels.get(LABEL_APP)?.clone(),
                    id: c.id.unwrap_or_default(),
                    image: c.image.unwrap_or_default(),
                    state: c.state.map(|s| s.to_string()).unwrap_or_default(),
                })
            })
            .collect())
    }

    /// Saves a container's filesystem as `repo:tag` (the container is paused while it is read).
    pub async fn commit(&self, name: &str, repo: &str, tag: &str) -> Result<(), DockerError> {
        let opts = bollard::query_parameters::CommitContainerOptionsBuilder::default()
            .container(name)
            .repo(repo)
            .tag(tag)
            .pause(true)
            .build();
        match self.docker.commit_container(opts, bollard::models::ContainerConfig::default()).await {
            Ok(_) => Ok(()),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Err(DockerError::NotFound(name.to_string())),
            Err(e) => Err(e.into()),
        }
    }

    /// Pushes `repo:tag` and returns the digest the registry stored, when Docker says it.
    pub async fn push(&self, repo: &str, tag: &str, creds: Option<DockerCredentials>) -> Result<Option<String>, DockerError> {
        let opts = bollard::query_parameters::PushImageOptionsBuilder::default().tag(tag).build();
        let mut push = self.docker.push_image(repo, Some(opts), creds);
        let mut digest = None;
        while let Some(item) = push.next().await {
            let info = item?;
            // The last status line is "<tag>: digest: sha256:... size: N".
            if let Some(d) = info.status.as_deref().and_then(|s| s.split("digest: ").nth(1)).and_then(|r| r.split_whitespace().next()) {
                digest = Some(d.to_string());
            }
        }
        Ok(digest)
    }

    /// An image's size in bytes, and the digests registries know it by.
    pub async fn image_size(&self, image: &str) -> Result<(u64, Vec<String>), DockerError> {
        let i = self.docker.inspect_image(image, None::<bollard::query_parameters::InspectImageOptions>).await?;
        Ok((i.size.unwrap_or(0).max(0) as u64, i.repo_digests.unwrap_or_default()))
    }

    /// Removes a local image tag; a missing one is fine.
    pub async fn remove_image(&self, image: &str) -> Result<(), DockerError> {
        match self.docker.remove_image(image, None::<bollard::query_parameters::RemoveImageOptions>, None).await {
            Ok(_) | Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Ok(()),
            Err(e) => Err(e.into()),
        }
    }

    /// Freezes a container with its memory (a sleeping service). Pausing one that is already paused is fine.
    pub async fn pause(&self, name: &str) -> Result<(), DockerError> {
        let c = self.inspect(name).await?;
        if c.state == "paused" {
            return Ok(());
        }
        self.docker.pause_container(name).await?;
        Ok(())
    }

    /// Resumes a paused container. Returns false when it was not paused (nothing to do).
    pub async fn unpause(&self, name: &str) -> Result<bool, DockerError> {
        let c = self.inspect(name).await?;
        if c.state != "paused" {
            return Ok(false);
        }
        self.resume(name).await?;
        Ok(true)
    }

    /// Resumes a container the caller has just seen paused: one call to Docker, no inspect first (a wake is on a
    /// visitor's clock).
    pub async fn resume(&self, name: &str) -> Result<(), DockerError> {
        match self.docker.unpause_container(name).await {
            Ok(()) => Ok(()),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Err(DockerError::NotFound(name.to_string())),
            Err(e) => Err(e.into()),
        }
    }

    pub async fn stop(&self, name: &str, remove: bool) -> Result<(), DockerError> {
        self.inspect(name).await?; // maps 404 to NotFound
        match self.docker.stop_container(name, None::<StopContainerOptions>).await {
            // 304: already stopped
            Ok(_) | Err(bollard::errors::Error::DockerResponseServerError { status_code: 304, .. }) => {}
            Err(e) => return Err(e.into()),
        }
        if remove {
            let opts = RemoveContainerOptionsBuilder::default().force(true).build();
            self.docker.remove_container(name, Some(opts)).await?;
        }
        Ok(())
    }

    pub async fn status(&self, name: &str) -> Result<Option<Container>, DockerError> {
        match self.inspect(name).await {
            Ok(c) => Ok(Some(c)),
            Err(DockerError::NotFound(_)) => Ok(None),
            Err(e) => Err(e),
        }
    }

    async fn inspect(&self, name: &str) -> Result<Container, DockerError> {
        match self.docker.inspect_container(name, None::<InspectContainerOptions>).await {
            Ok(r) => Ok(Container {
                id: r.id.unwrap_or_default(),
                state: r
                    .state
                    .and_then(|s| s.status)
                    .map(|s| s.to_string())
                    .unwrap_or_default(),
                managed: r
                    .config
                    .as_ref()
                    .and_then(|c| c.labels.as_ref())
                    .and_then(|l| l.get(LABEL_MANAGED))
                    .is_some_and(|v| v == "true"),
                restarts: r.restart_count.unwrap_or(0).max(0) as u32,
                image: r.config.and_then(|c| c.image).unwrap_or_default(),
            }),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => {
                Err(DockerError::NotFound(name.to_string()))
            }
            Err(e) => Err(e.into()),
        }
    }

    /// The volume `name` if it exists: its labels and where Docker keeps it on this host.
    pub async fn volume(&self, name: &str) -> Result<Option<(HashMap<String, String>, String)>, DockerError> {
        match self.docker.inspect_volume(name).await {
            Ok(v) => Ok(Some((v.labels, v.mountpoint))),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Ok(None),
            Err(e) => Err(e.into()),
        }
    }

    pub async fn volume_create(&self, name: &str, labels: HashMap<String, String>) -> Result<(), DockerError> {
        let req = bollard::models::VolumeCreateRequest { name: Some(name.to_string()), labels: Some(labels), ..Default::default() };
        self.docker.create_volume(req).await?;
        Ok(())
    }

    /// Removes a volume. Docker refuses one that a container still mounts; that is not forced.
    pub async fn volume_remove(&self, name: &str) -> Result<(), DockerError> {
        match self.docker.remove_volume(name, None::<bollard::query_parameters::RemoveVolumeOptions>).await {
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Err(DockerError::NotFound(name.to_string())),
            other => Ok(other?),
        }
    }

    /// The volumes a container mounts: (volume name, path inside the container).
    pub async fn volume_mounts(&self, container: &str) -> Result<Vec<(String, String)>, DockerError> {
        let r = self.docker.inspect_container(container, None::<InspectContainerOptions>).await?;
        Ok(r.mounts
            .unwrap_or_default()
            .into_iter()
            .filter(|m| m.typ.as_deref() == Some("volume"))
            .filter_map(|m| Some((m.name?, m.destination?)))
            .collect())
    }

    /// Makes a command to run inside a running container, with standard input, output and (when
    /// `tty`) a pseudo-terminal. It runs unprivileged, with the container's own limits and restrictions.
    pub async fn exec_create(
        &self,
        name: &str,
        cmd: Vec<String>,
        tty: bool,
        env: Vec<String>,
        workdir: Option<String>,
    ) -> Result<String, DockerError> {
        let opts = bollard::exec::CreateExecOptions {
            working_dir: workdir,
            attach_stdin: Some(true),
            attach_stdout: Some(true),
            attach_stderr: Some(true),
            tty: Some(tty),
            cmd: Some(cmd),
            env: (!env.is_empty()).then_some(env),
            ..Default::default()
        };
        match self.docker.create_exec(name, opts).await {
            Ok(r) => Ok(r.id),
            Err(bollard::errors::Error::DockerResponseServerError { status_code: 404, .. }) => Err(DockerError::NotFound(name.to_string())),
            Err(e) => Err(e.into()),
        }
    }

    /// Runs the command made by `exec_create`: what it writes (stderr marked) and where its input goes.
    pub async fn exec_start(&self, id: &str, tty: bool) -> Result<ExecStreams, DockerError> {
        let opts = bollard::exec::StartExecOptions { detach: false, tty, output_capacity: Some(64 * 1024) };
        match self.docker.start_exec(id, Some(opts)).await? {
            bollard::exec::StartExecResults::Attached { output, input } => Ok(ExecStreams {
                output: Box::pin(output.map(|item| {
                    item.map(|o| match o {
                        bollard::container::LogOutput::StdErr { message } => (true, message.to_vec()),
                        other => (false, other.into_bytes().to_vec()),
                    })
                    .map_err(DockerError::from)
                })),
                input,
            }),
            bollard::exec::StartExecResults::Detached => Err(DockerError::Foreign("the command started detached".into())),
        }
    }

    pub async fn exec_resize(&self, id: &str, cols: u16, rows: u16) -> Result<(), DockerError> {
        Ok(self.docker.resize_exec(id, bollard::exec::ResizeExecOptions { height: rows, width: cols }).await?)
    }

    /// Whether the command still runs, its exit code and its pid on the host (0 when unknown).
    pub async fn exec_inspect(&self, id: &str) -> Result<(bool, Option<i64>, i64), DockerError> {
        let r = self.docker.inspect_exec(id).await?;
        Ok((r.running.unwrap_or(false), r.exit_code, r.pid.unwrap_or(0)))
    }

    /// Runs `cmd` in the container and returns what it printed on standard output (at most 64 KiB), or an error when it
    /// failed or took longer than ten seconds.
    pub async fn exec_output(&self, name: &str, cmd: Vec<String>) -> Result<String, DockerError> {
        let id = self.exec_create(name, cmd, false, Vec::new(), None).await?;
        let run = async {
            let mut streams = self.exec_start(&id, false).await?;
            drop(streams.input);
            let mut out = Vec::new();
            while let Some(item) = streams.output.next().await {
                let (is_err, bytes) = item?;
                if !is_err && out.len() < 64 * 1024 {
                    out.extend(bytes);
                }
            }
            Ok::<_, DockerError>(out)
        };
        let out = tokio::time::timeout(std::time::Duration::from_secs(10), run)
            .await
            .map_err(|_| DockerError::Foreign("the command took too long".into()))??;
        match self.exec_inspect(&id).await? {
            (false, Some(0), _) => Ok(String::from_utf8_lossy(&out).into_owned()),
            _ => Err(DockerError::Foreign("the command failed".into())),
        }
    }

    /// Runs `cmd` in the container without attaching to it, and waits for it to finish.
    pub async fn exec_quiet(&self, name: &str, cmd: Vec<String>) -> Result<(), DockerError> {
        let id = self.exec_create(name, cmd, false, Vec::new(), None).await?;
        let opts = bollard::exec::StartExecOptions { detach: true, tty: false, output_capacity: None };
        self.docker.start_exec(&id, Some(opts)).await?;
        Ok(())
    }

    /// Like `logs`, but Docker stamps each record with its time (`2026-01-02T03:04:05.123456789Z `) and
    /// `since_nanos` is Unix nanoseconds, rounded down to the second Docker understands, so the first
    /// few records may be ones already seen. Following ends when the container stops.
    pub fn logs_stamped(
        &self,
        name: &str,
        follow: bool,
        tail: u32,
        since_nanos: i64,
    ) -> impl Stream<Item = Result<(bool, Vec<u8>), DockerError>> {
        let tail = if tail == 0 { "all".to_string() } else { tail.to_string() };
        let since = (since_nanos.max(0) / 1_000_000_000).clamp(0, i32::MAX as i64) as i32;
        let opts = LogsOptionsBuilder::default()
            .stdout(true)
            .stderr(true)
            .follow(follow)
            .timestamps(true)
            .since(since)
            .tail(&tail)
            .build();
        self.docker.logs(name, Some(opts)).map(|r| {
            use bollard::container::LogOutput::*;
            match r? {
                StdErr { message } => Ok((true, message.to_vec())),
                StdOut { message } | Console { message } | StdIn { message } => Ok((false, message.to_vec())),
            }
        })
    }

    /// Yields (is_stderr, bytes) per log record.
    pub fn logs(
        &self,
        name: &str,
        follow: bool,
        tail: u32,
        since_unix: i64,
    ) -> impl Stream<Item = Result<(bool, Vec<u8>), DockerError>> {
        let tail = if tail == 0 { "all".to_string() } else { tail.to_string() };
        let opts = LogsOptionsBuilder::default()
            .stdout(true)
            .stderr(true)
            .follow(follow)
            .since(since_unix.clamp(0, i32::MAX as i64) as i32)
            .tail(&tail)
            .build();
        self.docker.logs(name, Some(opts)).map(|r| {
            use bollard::container::LogOutput::*;
            match r? {
                StdErr { message } => Ok((true, message.to_vec())),
                StdOut { message } | Console { message } | StdIn { message } => {
                    Ok((false, message.to_vec()))
                }
            }
        })
    }
}

/// Splits an image reference into what to pull and the tag to ask for.
///
/// `repo@sha256:...` is pinned by digest and has no tag. Otherwise the tag is
/// after the last ':' unless that colon belongs to a registry port, and a
/// reference without one means `latest`.
pub fn split_image(image: &str) -> (&str, Option<&str>) {
    if image.contains('@') {
        return (image, None);
    }
    match image.rsplit_once(':') {
        Some((repo, tag)) if !tag.contains('/') => (repo, Some(tag)),
        _ => (image, Some("latest")),
    }
}
