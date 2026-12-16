use bollard::{
    models::{ContainerCreateBody, HostConfig, PortBinding},
    query_parameters::{
        CreateContainerOptionsBuilder, CreateImageOptionsBuilder, InspectContainerOptions,
        LogsOptionsBuilder, RemoveContainerOptionsBuilder, StopContainerOptions,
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

pub struct Container {
    pub id: String,
    pub state: String,
    pub image: String,
}

pub struct DeploySpec {
    pub name: String,
    pub image: String,
    pub env: HashMap<String, String>,
    pub ports: Vec<(u16, u16)>, // (host, container)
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

    pub async fn deploy(&self, spec: DeploySpec) -> Result<String, DockerError> {
        let (repo, tag) = split_image(&spec.image);
        let opts = CreateImageOptionsBuilder::default().from_image(repo).tag(tag).build();
        let mut pull = self.docker.create_image(Some(opts), None, None);
        while let Some(item) = pull.next().await {
            item?;
        }

        // Replace any existing container with the same name.
        self.stop(&spec.name, true).await.or_else(|e| match e {
            DockerError::NotFound(_) => Ok(()),
            e => Err(e),
        })?;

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
            host_config: Some(HostConfig { port_bindings: Some(bindings), ..Default::default() }),
            ..Default::default()
        };
        let create = self
            .docker
            .create_container(
                Some(CreateContainerOptionsBuilder::default().name(&spec.name).build()),
                body,
            )
            .await?;
        self.docker.start_container(&create.id, None).await?;
        Ok(create.id)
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
    ) -> impl Stream<Item = Result<(bool, Vec<u8>), DockerError>> {
        let tail = if tail == 0 { "all".to_string() } else { tail.to_string() };
        let opts = LogsOptionsBuilder::default()
            .stdout(true)
            .stderr(true)
            .follow(follow)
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
