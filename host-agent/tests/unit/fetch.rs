use std::path::{Path, PathBuf};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    error::AgentError,
    static_site::fetch::{extract, safe_rel_path},
};


#[test]
fn safe_paths() {
    assert_eq!(safe_rel_path(Path::new("a/b.txt")).unwrap(), PathBuf::from("a/b.txt"));
    assert_eq!(safe_rel_path(Path::new("./a/./b")).unwrap(), PathBuf::from("a/b"));
    for bad in ["../x", "a/../../x", "/etc/passwd", "a/..", "", ".", "./"] {
        assert!(safe_rel_path(Path::new(bad)).is_err(), "{bad:?} should be rejected");
    }
}

/// Builds a tar.gz in memory from raw header-level entries, so tests can
/// create hostile archives the high-level builder would refuse to write.
fn archive(entries: &[(&str, tar::EntryType, &[u8], Option<&str>)]) -> Vec<u8> {
    let mut raw = Vec::new();
    {
        let gz = flate2::write::GzEncoder::new(&mut raw, flate2::Compression::fast());
        let mut b = tar::Builder::new(gz);
        for (path, kind, data, link) in entries {
            let mut h = tar::Header::new_gnu();
            h.set_entry_type(*kind);
            h.set_size(data.len() as u64);
            h.set_mode(0o644);
            if let Some(l) = link {
                h.set_link_name(l).unwrap();
            }
            // set_path rejects ".." so write the name bytes directly.
            let name = path.as_bytes();
            h.as_old_mut().name[..name.len()].copy_from_slice(name);
            h.set_cksum();
            b.append(&h, *data).unwrap();
        }
        b.into_inner().unwrap().finish().unwrap();
    }
    raw
}

fn run(entries: &[(&str, tar::EntryType, &[u8], Option<&str>)]) -> (Result<usize, AgentError>, tempfile::TempDir) {
    let dir = tempfile::tempdir().unwrap();
    let tgz = dir.path().join("a.tgz");
    std::fs::write(&tgz, archive(entries)).unwrap();
    let out = dir.path().join("out");
    std::fs::create_dir(&out).unwrap();
    let r = extract(&tgz, &out, &CancellationToken::new());
    (r, dir)
}

use tar::EntryType::{Directory, Regular, Symlink};

#[test]
fn extracts_regular_files_and_dirs() {
    let (r, dir) = run(&[("assets/", Directory, b"", None), ("index.html", Regular, b"<h1>hi</h1>", None), ("assets/app.js", Regular, b"x", None)]);
    assert_eq!(r.unwrap(), 2);
    assert_eq!(std::fs::read(dir.path().join("out/index.html")).unwrap(), b"<h1>hi</h1>");
    assert!(dir.path().join("out/assets/app.js").exists());
}

#[test]
fn rejects_path_traversal_and_writes_nothing_outside() {
    let (r, dir) = run(&[("../evil.txt", Regular, b"pwned", None)]);
    assert!(matches!(r, Err(AgentError::InvalidArgument(_))));
    assert!(!dir.path().join("evil.txt").exists());
    let (r, _d) = run(&[("/tmp/ta-abs-evil", Regular, b"x", None)]);
    assert!(r.is_err());
    assert!(!Path::new("/tmp/ta-abs-evil").exists());
}

#[test]
fn rejects_symlinks_and_other_entry_types() {
    let (r, _d) = run(&[("link", Symlink, b"", Some("/etc/passwd"))]);
    assert!(matches!(r, Err(AgentError::InvalidArgument(m)) if m.contains("unsupported entry type")));
    let (r, _d) = run(&[("hard", tar::EntryType::Link, b"", Some("index.html"))]);
    assert!(r.is_err());
}

#[test]
fn rejects_duplicate_entries() {
    let (r, _d) = run(&[("a.txt", Regular, b"1", None), ("a.txt", Regular, b"2", None)]);
    assert!(matches!(r, Err(AgentError::InvalidArgument(m)) if m.contains("duplicate")));
}

#[test]
fn rejects_non_archives() {
    let dir = tempfile::tempdir().unwrap();
    let f = dir.path().join("x.tgz");
    std::fs::write(&f, b"definitely not gzip").unwrap();
    assert!(extract(&f, dir.path(), &CancellationToken::new()).is_err());
}

#[test]
fn extraction_stops_when_cancelled() {
    let dir = tempfile::tempdir().unwrap();
    let tgz = dir.path().join("a.tgz");
    std::fs::write(&tgz, archive(&[("a.txt", Regular, b"1", None)])).unwrap();
    let cancel = CancellationToken::new();
    cancel.cancel();
    assert!(matches!(extract(&tgz, dir.path(), &cancel), Err(AgentError::Cancelled)));
}
