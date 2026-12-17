pub mod config;
pub mod conn;
pub mod deploy;
pub mod dispatch;
pub mod docker;
pub mod error;
pub mod events;
pub mod host;
pub mod isolation;
pub mod logs;
pub mod logship;
pub mod metrics;
pub mod redact;
pub mod state;
pub mod static_site;

pub mod pb {
    tonic::include_proto!("deployer.v1");
}

use std::{collections::HashMap, sync::Arc};

/// Shared agent state handed to every session and command.
pub struct Agent {
    pub cfg: config::Config,
    pub docker: docker::Engine,
    pub state: state::StateStore,
    app_locks: std::sync::Mutex<HashMap<String, Arc<tokio::sync::Mutex<()>>>>,
    /// Secret values per app, memory only. Filled by deploys, or rebuilt from
    /// the running container after an agent restart.
    secrets: std::sync::Mutex<HashMap<String, Vec<String>>>,
}

impl Agent {
    pub fn new(cfg: config::Config) -> anyhow::Result<Arc<Self>> {
        let docker = docker::Engine::connect(cfg.docker_socket.as_deref())?;
        let state = state::StateStore::open(&cfg.state_dir)?;
        Ok(Arc::new(Self { cfg, docker, state, app_locks: Default::default(), secrets: Default::default() }))
    }

    pub fn remember_secrets(&self, app: &str, values: Vec<String>) {
        self.secrets.lock().unwrap().insert(app.to_string(), values);
    }

    pub fn forget_secrets(&self, app: &str) {
        self.secrets.lock().unwrap().remove(app);
    }

    pub fn known_secrets(&self, app: &str) -> Option<Vec<String>> {
        self.secrets.lock().unwrap().get(app).cloned()
    }

    /// Commands that change one app run one at a time. Hold the returned guard
    /// for the whole operation.
    pub async fn lock_app(&self, app: &str) -> tokio::sync::OwnedMutexGuard<()> {
        let lock = self.app_locks.lock().unwrap().entry(app.to_string()).or_default().clone();
        lock.lock_owned().await
    }
}
