//! Last-known-good deploy per app, kept in one JSON file.
//!
//! Secret values never reach disk: `AppRecord::from_spec` drops the values of
//! every key listed in `secret_keys`.

use serde::{Deserialize, Serialize};
use std::{
    collections::BTreeMap,
    io::Write,
    path::{Path, PathBuf},
};
use tokio::sync::Mutex;

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct AppRecord {
    pub container_id: String,
    pub image: String,
    /// Non-secret env only.
    pub env: BTreeMap<String, String>,
    pub secret_keys: Vec<String>,
    pub ports: Vec<(u16, u16)>,
    pub deploy_id: String,
    pub deployed_at_unix: i64,
}

impl AppRecord {
    pub fn new(
        container_id: String,
        image: String,
        env: &std::collections::HashMap<String, String>,
        secret_keys: &[String],
        ports: Vec<(u16, u16)>,
        deploy_id: String,
    ) -> Self {
        let env = env
            .iter()
            .filter(|(k, _)| !secret_keys.contains(k))
            .map(|(k, v)| (k.clone(), v.clone()))
            .collect();
        let deployed_at_unix = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_secs() as i64)
            .unwrap_or(0);
        Self { container_id, image, env, secret_keys: secret_keys.to_vec(), ports, deploy_id, deployed_at_unix }
    }
}

#[derive(Default, Serialize, Deserialize)]
struct Data {
    apps: BTreeMap<String, AppRecord>,
    /// Unix nanoseconds of the last log line shipped for each app.
    #[serde(default)]
    log_cursors: BTreeMap<String, i64>,
}

pub struct StateStore {
    path: PathBuf,
    data: Mutex<Data>,
}

impl StateStore {
    /// Creates `dir` if needed and loads `state.json`. A missing file is an
    /// empty state; a corrupt one is an error rather than silent data loss.
    pub fn open(dir: &Path) -> anyhow::Result<Self> {
        std::fs::create_dir_all(dir)
            .map_err(|e| anyhow::anyhow!("cannot create state directory {}: {e} (set state_dir, or run as a user that can write there)", dir.display()))?;
        let path = dir.join("state.json");
        let data = match std::fs::read(&path) {
            Ok(bytes) => serde_json::from_slice(&bytes)
                .map_err(|e| anyhow::anyhow!("{} is corrupt: {e}", path.display()))?,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Data::default(),
            Err(e) => return Err(anyhow::anyhow!("cannot read {}: {e}", path.display())),
        };
        Ok(Self { path, data: Mutex::new(data) })
    }

    pub async fn get(&self, app: &str) -> Option<AppRecord> {
        self.data.lock().await.apps.get(app).cloned()
    }

    pub async fn all(&self) -> BTreeMap<String, AppRecord> {
        self.data.lock().await.apps.clone()
    }

    pub async fn upsert(&self, app: &str, record: AppRecord) -> anyhow::Result<()> {
        let mut data = self.data.lock().await;
        data.apps.insert(app.to_string(), record);
        self.save(&data)
    }

    pub async fn remove(&self, app: &str) -> anyhow::Result<()> {
        let mut data = self.data.lock().await;
        let removed = data.apps.remove(app).is_some() | data.log_cursors.remove(app).is_some();
        if removed {
            self.save(&data)?;
        }
        Ok(())
    }

    /// Where log shipping for `app` left off, as Unix nanoseconds.
    pub async fn log_cursor(&self, app: &str) -> Option<i64> {
        self.data.lock().await.log_cursors.get(app).copied()
    }

    /// Records how far logs have been shipped. Only moves forward.
    pub async fn set_log_cursor(&self, app: &str, nanos: i64) -> anyhow::Result<()> {
        let mut data = self.data.lock().await;
        if data.log_cursors.get(app).is_some_and(|&c| c >= nanos) {
            return Ok(());
        }
        data.log_cursors.insert(app.to_string(), nanos);
        self.save(&data)
    }

    /// Write to a temp file, fsync, then rename, so a crash leaves either the
    /// old file or the new one.
    fn save(&self, data: &Data) -> anyhow::Result<()> {
        let tmp = self.path.with_extension("json.tmp");
        let mut f = std::fs::File::create(&tmp)?;
        f.write_all(&serde_json::to_vec_pretty(data)?)?;
        f.sync_all()?;
        std::fs::rename(&tmp, &self.path)?;
        Ok(())
    }
}
