use std::{collections::BTreeMap, path::PathBuf};
use tokio_util::sync::CancellationToken;
use transform_agent::{error::AgentError, static_site::hash::*};


fn local(entries: &[(&str, &str)]) -> BTreeMap<String, LocalFile> {
    entries
        .iter()
        .map(|(p, h)| (p.to_string(), LocalFile { abs: PathBuf::from(p), hash: h.to_string(), size: 1 }))
        .collect()
}

fn remote(entries: &[(&str, &str)]) -> BTreeMap<String, String> {
    entries.iter().map(|(p, h)| (p.to_string(), h.to_string())).collect()
}

#[test]
fn diff_finds_new_changed_unchanged_and_removed() {
    let old = remote(&[("same", "1"), ("changed", "1"), ("gone", "1")]);
    let new = local(&[("same", "1"), ("changed", "2"), ("added", "1")]);
    let d = diff(&old, &new);
    assert_eq!(d, Diff { upload: vec!["added".into(), "changed".into()], unchanged: 1, delete: vec!["gone".into()] });
}

#[test]
fn diff_against_nothing_uploads_everything() {
    let d = diff(&BTreeMap::new(), &local(&[("a", "1"), ("b", "2")]));
    assert_eq!((d.upload.len(), d.unchanged, d.delete.len()), (2, 0, 0));
}

#[test]
fn hashes_files_with_stable_keys() {
    let dir = tempfile::tempdir().unwrap();
    std::fs::create_dir_all(dir.path().join("assets/img")).unwrap();
    std::fs::write(dir.path().join("index.html"), b"hello").unwrap();
    std::fs::write(dir.path().join("assets/img/a.png"), b"").unwrap();
    let files = hash_dir(dir.path(), &CancellationToken::new()).unwrap();
    assert_eq!(files.keys().collect::<Vec<_>>(), ["assets/img/a.png", "index.html"]);
    assert_eq!(files["index.html"].hash, blake3::hash(b"hello").to_hex().to_string());
    assert_eq!((files["index.html"].size, files["assets/img/a.png"].size), (5, 0));
}

#[test]
fn same_content_same_hash_different_content_different_hash() {
    let dir = tempfile::tempdir().unwrap();
    std::fs::write(dir.path().join("a"), b"x").unwrap();
    std::fs::write(dir.path().join("b"), b"x").unwrap();
    std::fs::write(dir.path().join("c"), b"y").unwrap();
    let f = hash_dir(dir.path(), &CancellationToken::new()).unwrap();
    assert_eq!(f["a"].hash, f["b"].hash);
    assert_ne!(f["a"].hash, f["c"].hash);
}

#[test]
fn an_artifact_cannot_carry_its_own_manifest() {
    let dir = tempfile::tempdir().unwrap();
    std::fs::write(dir.path().join(MANIFEST_NAME), b"{}").unwrap();
    assert!(matches!(hash_dir(dir.path(), &CancellationToken::new()), Err(AgentError::InvalidArgument(_))));
}

#[test]
fn content_types() {
    assert_eq!(content_type("index.html"), "text/html; charset=utf-8");
    assert_eq!(content_type("a/b.css"), "text/css; charset=utf-8");
    assert_eq!(content_type("app.js"), "text/javascript; charset=utf-8");
    assert_eq!(content_type("data.json"), "application/json; charset=utf-8");
    assert_eq!(content_type("logo.svg"), "image/svg+xml; charset=utf-8");
    assert_eq!(content_type("photo.png"), "image/png");
    assert_eq!(content_type("blob.unknownext"), "application/octet-stream");
}

#[test]
fn cache_control_rules() {
    for hashed in ["assets/app.3f2a9c1b.js", "main-9be31a77c2.css", "static/chunk_0a1b2c3d4e.woff2", "x/y.DEADBEEF01.png"] {
        assert_eq!(cache_control(hashed), CACHE_IMMUTABLE, "{hashed}");
    }
    for revalidate in [
        "index.html", "about.htm", "assets/app.3f2a9c1b.html", // html is never immutable
        "app.js", "logo.png", "report-20240101.pdf", // date, not a hash
        "feedback.js", "deadbeef.js", // first segment is the base name
        "v1.2.3.js", "data.json",
    ] {
        assert_eq!(cache_control(revalidate), CACHE_REVALIDATE, "{revalidate}");
    }
}
