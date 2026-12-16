pub mod config;
pub mod conn;
pub mod dispatch;
pub mod docker;
pub mod error;

pub mod pb {
    tonic::include_proto!("deployer.v1");
}

use std::sync::Arc;

/// Shared agent state handed to every session and command.
pub struct Agent {
    pub cfg: config::Config,
    pub docker: docker::Engine,
}

impl Agent {
    pub fn new(cfg: config::Config) -> anyhow::Result<Arc<Self>> {
        let docker = docker::Engine::connect(cfg.docker_socket.as_deref())?;
        Ok(Arc::new(Self { cfg, docker }))
    }
}
