pub mod config;
pub mod conn;
pub mod deploy;
pub mod dispatch;
pub mod docker;
pub mod error;
pub mod events;
pub mod exec;
pub mod host;
pub mod isolation;
pub mod logs;
pub mod logship;
pub mod metrics;
pub mod redact;
pub mod sleep;
pub mod snapshot;
pub mod state;
pub mod volume;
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
    /// Sessions open per app (see `exec`).
    execs: std::sync::Mutex<HashMap<String, usize>>,
    /// Where persistent volumes live and how their usage is read.
    pub volumes: volume::LocalDriver,
}

impl Agent {
    pub fn new(cfg: config::Config) -> anyhow::Result<Arc<Self>> {
        let docker = docker::Engine::connect(cfg.docker_socket.as_deref())?;
        let state = state::StateStore::open(&cfg.state_dir)?;
        Ok(Arc::new(Self { cfg, docker, state, app_locks: Default::default(), secrets: Default::default(), execs: Default::default(), volumes: Default::default() }))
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

    /// A place for one more session on `app`, or an error when it has `exec::MAX_PER_APP` already.
    pub fn take_exec(self: &Arc<Self>, app: &str) -> Result<exec::Slot, error::AgentError> {
        let mut open = self.execs.lock().unwrap();
        let n = open.entry(app.to_string()).or_default();
        if *n >= exec::MAX_PER_APP {
            return Err(error::AgentError::InvalidArgument(format!(
                "this app already has {} shells open; close one first",
                exec::MAX_PER_APP
            )));
        }
        *n += 1;
        Ok(exec::Slot { agent: self.clone(), app: app.to_string() })
    }

    pub(crate) fn release_exec(&self, app: &str) {
        let mut open = self.execs.lock().unwrap();
        if let Some(n) = open.get_mut(app) {
            *n = n.saturating_sub(1);
            if *n == 0 {
                open.remove(app);
            }
        }
    }

    /// Commands that change one app run one at a time. Hold the returned guard
    /// for the whole operation.
    pub async fn lock_app(&self, app: &str) -> tokio::sync::OwnedMutexGuard<()> {
        let lock = self.app_locks.lock().unwrap().entry(app.to_string()).or_default().clone();
        lock.lock_owned().await
    }
}
