mod config;
mod docker;

use docker::{DeploySpec, DockerError, Engine};
use std::pin::Pin;
use tokio_stream::{Stream, StreamExt};
use tonic::{
    transport::{Certificate, Identity, Server, ServerTlsConfig},
    Request, Response, Status,
};

pub mod pb {
    tonic::include_proto!("deployer.v1");
}

use pb::deployer_server::{Deployer, DeployerServer};
use pb::*;

struct Agent {
    docker: Engine,
}

impl From<DockerError> for Status {
    fn from(e: DockerError) -> Self {
        match e {
            DockerError::NotFound(n) => Status::not_found(format!("container {n} not found")),
            DockerError::Api(e) => Status::internal(e.to_string()),
        }
    }
}

fn require_name(name: &str) -> Result<(), Status> {
    if name.is_empty() {
        return Err(Status::invalid_argument("name is required"));
    }
    Ok(())
}

#[tonic::async_trait]
impl Deployer for Agent {
    async fn ping(&self, _: Request<PingRequest>) -> Result<Response<PingResponse>, Status> {
        Ok(Response::new(PingResponse { agent_version: env!("CARGO_PKG_VERSION").to_string() }))
    }

    async fn deploy(&self, req: Request<DeployRequest>) -> Result<Response<DeployResponse>, Status> {
        let r = req.into_inner();
        require_name(&r.name)?;
        if r.image.is_empty() {
            return Err(Status::invalid_argument("image is required"));
        }
        let mut ports = Vec::new();
        for p in r.ports {
            let h = u16::try_from(p.host_port).map_err(|_| Status::invalid_argument("bad host_port"))?;
            let c = u16::try_from(p.container_port).map_err(|_| Status::invalid_argument("bad container_port"))?;
            ports.push((h, c));
        }
        let container_id = self
            .docker
            .deploy(DeploySpec { name: r.name, image: r.image, env: r.env, ports })
            .await?;
        Ok(Response::new(DeployResponse { container_id }))
    }

    async fn stop(&self, req: Request<StopRequest>) -> Result<Response<StopResponse>, Status> {
        let r = req.into_inner();
        require_name(&r.name)?;
        self.docker.stop(&r.name, r.remove).await?;
        Ok(Response::new(StopResponse {}))
    }

    async fn status(&self, req: Request<StatusRequest>) -> Result<Response<StatusResponse>, Status> {
        let r = req.into_inner();
        require_name(&r.name)?;
        let resp = match self.docker.status(&r.name).await? {
            Some(c) => StatusResponse { exists: true, state: c.state, image: c.image, container_id: c.id },
            None => StatusResponse::default(),
        };
        Ok(Response::new(resp))
    }

    type StreamLogsStream = Pin<Box<dyn Stream<Item = Result<LogLine, Status>> + Send>>;

    async fn stream_logs(&self, req: Request<LogsRequest>) -> Result<Response<Self::StreamLogsStream>, Status> {
        let r = req.into_inner();
        require_name(&r.name)?;
        self.docker.status(&r.name).await?.ok_or_else(|| Status::not_found("container not found"))?;
        let s = self.docker.logs(&r.name, r.follow, r.tail).map(|item| match item {
            Ok((stderr, line)) => Ok(LogLine {
                stream: if stderr { log_line::Stream::Stderr } else { log_line::Stream::Stdout } as i32,
                line,
            }),
            Err(e) => Err(Status::from(e)),
        });
        Ok(Response::new(Box::pin(s)))
    }
}

#[tokio::main]
async fn main() -> anyhow::Result<()> {
    tracing_subscriber::fmt()
        .with_env_filter(tracing_subscriber::EnvFilter::try_from_default_env().unwrap_or_else(|_| "info".into()))
        .init();
    let cfg = config::Config::load()?;
    let docker = Engine::connect(cfg.docker_socket.as_deref())?;

    let mut server = Server::builder();
    match &cfg.tls {
        Some(t) => {
            let identity = Identity::from_pem(std::fs::read(&t.cert)?, std::fs::read(&t.key)?);
            let ca = Certificate::from_pem(std::fs::read(&t.client_ca)?);
            server = server.tls_config(ServerTlsConfig::new().identity(identity).client_ca_root(ca))?;
        }
        None => tracing::warn!("running WITHOUT TLS (--insecure)"),
    }

    tracing::info!(addr = %cfg.listen, mtls = cfg.tls.is_some(), "agent listening");
    server
        .add_service(DeployerServer::new(Agent { docker }))
        .serve_with_shutdown(cfg.listen, async {
            let _ = tokio::signal::ctrl_c().await;
        })
        .await?;
    Ok(())
}
