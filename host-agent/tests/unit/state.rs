use std::path::PathBuf;
use transform_agent::state::{AppRecord, StateStore};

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

#[tokio::test]
async fn the_log_cursor_survives_a_restart_only_moves_forward_and_goes_with_the_app() {
    let dir = tempdir("cursor");
    let store = StateStore::open(&dir).unwrap();
    assert_eq!(store.log_cursor("web").await, None);
    store.set_log_cursor("web", 500).await.unwrap();
    store.set_log_cursor("web", 300).await.unwrap(); // late and out of order: ignored
    drop(store);
    let again = StateStore::open(&dir).unwrap();
    assert_eq!(again.log_cursor("web").await, Some(500));
    again.remove("web").await.unwrap();
    assert_eq!(StateStore::open(&dir).unwrap().log_cursor("web").await, None);
}

#[tokio::test]
async fn a_state_file_from_before_log_cursors_still_opens() {
    let dir = tempdir("oldfile");
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(dir.join("state.json"), r#"{"apps":{}}"#).unwrap();
    assert_eq!(StateStore::open(&dir).unwrap().log_cursor("web").await, None);
}
