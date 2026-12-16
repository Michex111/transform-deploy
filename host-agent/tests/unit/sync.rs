use crate::mem_store::MemStore;
use std::collections::BTreeMap;
use tokio_util::sync::CancellationToken;
use transform_agent::{
    error::AgentError,
    pb::{DeployStaticSite, S3Target},
    static_site::{
        hash::{hash_dir, LocalFile, Manifest, CACHE_IMMUTABLE, MANIFEST_NAME},
        store::{normalize_prefix, object_key},
        sync, Plan, SyncStats,
    },
};


fn site(files: &[(&str, &str)]) -> (tempfile::TempDir, BTreeMap<String, LocalFile>) {
    let dir = tempfile::tempdir().unwrap();
    for (path, body) in files {
        let p = dir.path().join(path);
        std::fs::create_dir_all(p.parent().unwrap()).unwrap();
        std::fs::write(p, body).unwrap();
    }
    let hashed = hash_dir(dir.path(), &CancellationToken::new()).unwrap();
    (dir, hashed)
}

async fn run_sync(store: &MemStore, files: &BTreeMap<String, LocalFile>) -> Result<SyncStats, AgentError> {
    sync(store, files, &CancellationToken::new(), &|_, _| {}).await
}

#[tokio::test]
async fn first_deploy_uploads_everything_assets_before_html_manifest_last() {
    let (_d, files) = site(&[("index.html", "<h1>"), ("assets/app.3f2a9c1b.js", "js"), ("about.html", "a"), ("logo.png", "png")]);
    let store = MemStore::default();
    let stats = run_sync(&store, &files).await.unwrap();
    assert_eq!(stats, SyncStats { uploaded: 4, deleted: 0, unchanged: 0 });

    let log = store.take_log();
    let pos = |k: &str| log.iter().position(|l| l == &format!("put:{k}")).unwrap_or_else(|| panic!("{k} not uploaded: {log:?}"));
    for asset in ["assets/app.3f2a9c1b.js", "logo.png"] {
        for page in ["index.html", "about.html"] {
            assert!(pos(asset) < pos(page), "{asset} must precede {page}: {log:?}");
        }
    }
    assert_eq!(log.last().unwrap(), &format!("put:{MANIFEST_NAME}"), "manifest must be written last: {log:?}");
}

#[tokio::test]
async fn sets_content_type_and_cache_headers() {
    let (_d, files) = site(&[("index.html", "<h1>"), ("assets/app.3f2a9c1b.js", "js")]);
    let store = MemStore::default();
    run_sync(&store, &files).await.unwrap();
    assert_eq!(store.meta("index.html").unwrap(), ("text/html; charset=utf-8".into(), "no-cache".into()));
    assert_eq!(
        store.meta("assets/app.3f2a9c1b.js").unwrap(),
        ("text/javascript; charset=utf-8".into(), CACHE_IMMUTABLE.into())
    );
    assert_eq!(store.meta(MANIFEST_NAME).unwrap().0, "application/json");
}

#[tokio::test]
async fn redeploy_uploads_only_changes_and_deletes_removed_files() {
    let (_d1, v1) = site(&[("index.html", "v1"), ("same.txt", "s"), ("old.txt", "o")]);
    let store = MemStore::default();
    run_sync(&store, &v1).await.unwrap();
    store.take_log();

    let (_d2, v2) = site(&[("index.html", "v2"), ("same.txt", "s"), ("new.txt", "n")]);
    let stats = run_sync(&store, &v2).await.unwrap();
    assert_eq!(stats, SyncStats { uploaded: 2, deleted: 1, unchanged: 1 });
    assert_eq!(store.keys(), [MANIFEST_NAME, "index.html", "new.txt", "same.txt"]);
    assert_eq!(store.body("index.html").unwrap(), b"v2");
    let log = store.take_log();
    assert!(!log.contains(&"put:same.txt".to_string()), "unchanged file re-uploaded: {log:?}");
    assert!(log.contains(&"delete:old.txt".to_string()));
}

#[tokio::test]
async fn identical_redeploy_only_rewrites_the_manifest() {
    let (_d, files) = site(&[("a.txt", "1"), ("b.txt", "2")]);
    let store = MemStore::default();
    run_sync(&store, &files).await.unwrap();
    store.take_log();
    let stats = run_sync(&store, &files).await.unwrap();
    assert_eq!(stats, SyncStats { uploaded: 0, deleted: 0, unchanged: 2 });
    assert_eq!(store.take_log(), [format!("put:{MANIFEST_NAME}")]);
}

#[tokio::test]
async fn failed_upload_leaves_the_old_manifest_so_retry_converges() {
    let (_d1, v1) = site(&[("index.html", "v1"), ("gone.txt", "g")]);
    let store = MemStore::default();
    run_sync(&store, &v1).await.unwrap();
    let manifest_before = store.body(MANIFEST_NAME).unwrap();

    let (_d2, v2) = site(&[("index.html", "v2"), ("new.js", "n")]);
    *store.fail_put.lock().unwrap() = Some("new.js".into());
    assert!(run_sync(&store, &v2).await.is_err());
    assert_eq!(store.body(MANIFEST_NAME).unwrap(), manifest_before, "manifest must not advance");
    assert!(store.body("gone.txt").is_some(), "deletes must wait for uploads to succeed");

    *store.fail_put.lock().unwrap() = None;
    let stats = run_sync(&store, &v2).await.unwrap();
    assert_eq!(stats.deleted, 1);
    assert_eq!(store.keys(), [MANIFEST_NAME, "index.html", "new.js"]);
}

#[tokio::test]
async fn unreadable_manifest_uploads_everything_and_skips_deletes() {
    let store = MemStore::default();
    store.seed(MANIFEST_NAME, b"{ not json");
    store.seed("stray.txt", b"x");
    let (_d, files) = site(&[("a.txt", "1")]);
    let stats = run_sync(&store, &files).await.unwrap();
    assert_eq!(stats, SyncStats { uploaded: 1, deleted: 0, unchanged: 0 });
    assert!(store.body("stray.txt").is_some());
    assert!(serde_json::from_slice::<Manifest>(&store.body(MANIFEST_NAME).unwrap()).is_ok(), "manifest repaired");
}

#[tokio::test]
async fn cancelled_sync_does_not_write_the_manifest() {
    let (_d, files) = site(&[("a.txt", "1"), ("b.txt", "2")]);
    let store = MemStore::default();
    let cancel = CancellationToken::new();
    cancel.cancel();
    let r = sync(&store, &files, &cancel, &|_, _| {}).await;
    assert!(matches!(r, Err(AgentError::Cancelled)));
    assert!(store.body(MANIFEST_NAME).is_none());
}

#[tokio::test]
async fn reports_upload_progress() {
    let many: Vec<(String, String)> = (0..25).map(|i| (format!("f{i:02}.txt"), i.to_string())).collect();
    let refs: Vec<(&str, &str)> = many.iter().map(|(a, b)| (a.as_str(), b.as_str())).collect();
    let (_d, files) = site(&refs);
    let seen = std::sync::Mutex::new(Vec::new());
    sync(&MemStore::default(), &files, &CancellationToken::new(), &|phase, detail| {
        if phase == "uploading" {
            seen.lock().unwrap().push(detail.to_string());
        }
    })
    .await
    .unwrap();
    assert_eq!(*seen.lock().unwrap(), ["10/25", "20/25", "25/25"]);
}

fn req(f: impl FnOnce(&mut DeployStaticSite)) -> Result<Plan, AgentError> {
    let mut r = DeployStaticSite {
        site: "blog".into(),
        artifact_url: "https://example.com/a.tgz".into(),
        sha256: "a".repeat(64),
        target: Some(S3Target { bucket: "b".into(), prefix: "/sites/blog/".into(), region: "us-east-1".into(), endpoint: String::new() }),
    };
    f(&mut r);
    Plan::from_request(&r)
}

#[test]
fn request_validation() {
    assert_eq!(req(|_| {}).unwrap().prefix(), "sites/blog");
    assert!(req(|r| r.site = "Bad Site".into()).is_err());
    assert!(req(|r| r.artifact_url = "ftp://x/a.tgz".into()).is_err());
    assert!(req(|r| r.artifact_url = "file:///etc/passwd".into()).is_err());
    assert!(req(|r| r.sha256 = "xyz".into()).is_err());
    assert!(req(|r| r.target = None).is_err());
    assert!(req(|r| r.target.as_mut().unwrap().prefix = "a/../b".into()).is_err());
    assert!(req(|r| r.target.as_mut().unwrap().prefix = "a//b".into()).is_err());
    assert!(req(|r| r.target.as_mut().unwrap().endpoint = "minio:9000".into()).is_err());
    assert!(req(|r| r.target.as_mut().unwrap().prefix = String::new()).is_ok(), "bucket root is allowed");
}


#[test]
fn keys_and_prefixes() {
    assert_eq!(normalize_prefix("/sites/blog/"), "sites/blog");
    assert_eq!(normalize_prefix(""), "");
    assert_eq!(object_key("sites/blog", "a/b.css"), "sites/blog/a/b.css");
    assert_eq!(object_key("", "index.html"), "index.html");
}
