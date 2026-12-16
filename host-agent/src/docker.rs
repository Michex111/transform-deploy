use bollard::{
    auth::DockerCredentials,
    models::{ContainerCreateBody, HostConfig, PortBinding, RestartPolicy, RestartPolicyNameEnum},
    query_parameters::{
        CreateContainerOptionsBuilder, CreateImageOptionsBuilder, InspectContainerOptions,
        ListContainersOptionsBuilder, LogsOptionsBuilder, RemoveContainerOptionsBuilder,
        RenameContainerOptionsBuilder, StartContainerOptions, StatsOptionsBuilder, StopContainerOptions,
    },
    Docker,
};
use futures::{Stream, StreamExt};
use std::collections::HashMap;

#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    #[error("not found: {0}")]
    NotFound(String),
    #[error(transparent)]
    Api(#[from] bollard::errors::Error),
}

/// Held-aside name suffix during a deploy. App names are lowercase-only, so an
/// uppercase suffix can never collide with another app's container.
pub const PREV_SUFFIX: &str = "-PREV";
pub const LABEL_MANAGED: &str = "transform.managed";
pub const LABEL_APP: &str = "transform.app";
pub const LABEL_DEPLOY_ID: &str = "transform.deploy_id";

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
    pub labels: HashMap<String, String>,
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
        let opts = CreateImageOptionsBuilder::default().from_image(repo).tag(tag).build();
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
        for (host, cont) in &spec.ports {
            let key = format!("{cont}/tcp");
            exposed.push(key.clone());
            bindings.insert(
                key,
                Some(vec![PortBinding { host_ip: None, host_port: Some(host.to_string()) }]),
            );
        }
        let body = ContainerCreateBody {
            image: Some(spec.image.clone()),
            env: Some(spec.env.iter().map(|(k, v)| format!("{k}={v}")).collect()),
            exposed_ports: Some(exposed),
            labels: Some(spec.labels),
            host_config: Some(HostConfig {
                port_bindings: Some(bindings),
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

fn split_image(image: &str) -> (&str, &str) {
    // Tag is after the last ':' unless that colon belongs to a registry port.
    match image.rsplit_once(':') {
        Some((repo, tag)) if !tag.contains('/') => (repo, tag),
        _ => (image, "latest"),
    }
}
