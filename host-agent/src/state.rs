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
}

pub struct StateStore {
    path: PathBuf,
    data: Mutex<Data>,
}

impl StateStore {
    /// Creates `dir` if needed and loads `state.json`. A missing file is an
    /// empty state; a corrupt one is an error rather than silent data loss.
    pub fn open(dir: &Path) -> anyhow::Result<Self> {
        std::fs::create_dir_all(dir)?;
        let path = dir.join("state.json");
        let data = match std::fs::read(&path) {
            Ok(bytes) => serde_json::from_slice(&bytes)
                .map_err(|e| anyhow::anyhow!("{} is corrupt: {e}", path.display()))?,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Data::default(),
            Err(e) => return Err(e.into()),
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
        if data.apps.remove(app).is_some() {
            self.save(&data)?;
        }
        Ok(())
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashMap;

    fn record(secret: &[&str]) -> AppRecord {
        let env = HashMap::from([("PUBLIC".to_string(), "x".to_string()), ("TOKEN".to_string(), "hunter2hunter2".to_string())]);
        let secret_keys: Vec<String> = secret.iter().map(|s| s.to_string()).collect();
        AppRecord::new("cid".into(), "img:1".into(), &env, &secret_keys, vec![(8080, 80)], "d1".into())
    }

    #[test]
    fn secret_values_are_dropped() {
        let r = record(&["TOKEN"]);
        assert!(r.env.contains_key("PUBLIC"));
        assert!(!r.env.contains_key("TOKEN"));
        assert!(!serde_json::to_string(&r).unwrap().contains("hunter2"));
    }

    #[tokio::test]
    async fn round_trips_through_disk() {
        let dir = tempdir("roundtrip");
        let store = StateStore::open(&dir).unwrap();
        let saved = record(&["TOKEN"]);
        store.upsert("web", saved.clone()).await.unwrap();
        drop(store);
        let again = StateStore::open(&dir).unwrap();
        assert_eq!(again.get("web").await, Some(saved));
        again.remove("web").await.unwrap();
        assert!(StateStore::open(&dir).unwrap().get("web").await.is_none());
        std::fs::remove_dir_all(dir).ok();
    }

    #[tokio::test]
    async fn save_leaves_no_temp_file_and_corrupt_state_is_an_error() {
        let dir = tempdir("atomic");
        let store = StateStore::open(&dir).unwrap();
        store.upsert("web", record(&[])).await.unwrap();
        assert!(!dir.join("state.json.tmp").exists());
        std::fs::write(dir.join("state.json"), b"{not json").unwrap();
        assert!(StateStore::open(&dir).is_err());
        std::fs::remove_dir_all(dir).ok();
    }

    fn tempdir(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("ta-state-{tag}-{}", std::process::id()));
        std::fs::remove_dir_all(&dir).ok();
        dir
    }
}
