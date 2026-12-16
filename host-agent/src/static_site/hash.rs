//! Hashing a site, the manifest stored next to it, and per-file headers.

use crate::error::AgentError;
use rayon::prelude::*;
use serde::{Deserialize, Serialize};
use std::{
    collections::BTreeMap,
    io::Read,
    path::{Path, PathBuf},
};
use tokio_util::sync::CancellationToken;
use walkdir::WalkDir;

/// Remote file name, relative to the site prefix. Never part of the site itself.
pub const MANIFEST_NAME: &str = ".transform-manifest.json";

#[derive(Debug, Clone, PartialEq)]
pub struct LocalFile {
    pub abs: PathBuf,
    pub hash: String,
    pub size: u64,
}

/// Remote record of what is deployed: site-relative path -> blake3 hex.
#[derive(Debug, Default, Clone, PartialEq, Serialize, Deserialize)]
pub struct Manifest {
    pub version: u32,
    pub files: BTreeMap<String, String>,
}

impl Manifest {
    pub fn from_local(files: &BTreeMap<String, LocalFile>) -> Self {
        Self { version: 1, files: files.iter().map(|(k, v)| (k.clone(), v.hash.clone())).collect() }
    }
}

#[derive(Debug, Default, PartialEq)]
pub struct Diff {
    pub upload: Vec<String>,
    pub unchanged: usize,
    pub delete: Vec<String>,
}

/// What must be uploaded (new or changed) and deleted (gone from the new site).
pub fn diff(old: &BTreeMap<String, String>, new: &BTreeMap<String, LocalFile>) -> Diff {
    let mut d = Diff::default();
    for (path, file) in new {
        match old.get(path) {
            Some(h) if *h == file.hash => d.unchanged += 1,
            _ => d.upload.push(path.clone()),
        }
    }
    d.delete = old.keys().filter(|p| !new.contains_key(*p)).cloned().collect();
    d
}

/// Hashes every regular file under `root` in parallel. Keys use `/` separators.
/// Blocking; call from `spawn_blocking`.
pub fn hash_dir(root: &Path, cancel: &CancellationToken) -> Result<BTreeMap<String, LocalFile>, AgentError> {
    let mut paths = Vec::new();
    for entry in WalkDir::new(root).follow_links(false) {
        let entry = entry.map_err(|e| AgentError::Internal(format!("walking site: {e}")))?;
        if entry.file_type().is_file() {
            paths.push(entry.into_path());
        }
    }
    let hashed: Result<Vec<(String, LocalFile)>, AgentError> = paths
        .into_par_iter()
        .map(|abs| {
            if cancel.is_cancelled() {
                return Err(AgentError::Cancelled);
            }
            let rel = abs.strip_prefix(root).expect("walked under root");
            let key = rel.components().map(|c| c.as_os_str().to_string_lossy()).collect::<Vec<_>>().join("/");
            let (hash, size) = hash_file(&abs).map_err(|e| AgentError::Internal(format!("hashing {key}: {e}")))?;
            Ok((key, LocalFile { abs, hash, size }))
        })
        .collect();
    let files: BTreeMap<_, _> = hashed?.into_iter().collect();
    if files.contains_key(MANIFEST_NAME) {
        return Err(AgentError::InvalidArgument(format!("artifact must not contain {MANIFEST_NAME}")));
    }
    Ok(files)
}

fn hash_file(path: &Path) -> std::io::Result<(String, u64)> {
    let mut f = std::fs::File::open(path)?;
    let mut hasher = blake3::Hasher::new();
    let mut buf = vec![0u8; 1024 * 1024];
    let mut size = 0u64;
    loop {
        let n = f.read(&mut buf)?;
        if n == 0 {
            return Ok((hasher.finalize().to_hex().to_string(), size));
        }
        hasher.update(&buf[..n]);
        size += n as u64;
    }
}

pub fn content_type(path: &str) -> String {
    let mime = mime_guess::from_path(path).first_or_octet_stream();
    let essence = mime.essence_str();
    let text_like = mime.type_() == mime_guess::mime::TEXT
        || matches!(essence, "application/javascript" | "application/json" | "application/xml" | "image/svg+xml");
    if text_like {
        format!("{essence}; charset=utf-8")
    } else {
        essence.to_string()
    }
}

pub const CACHE_IMMUTABLE: &str = "public, max-age=31536000, immutable";
pub const CACHE_REVALIDATE: &str = "no-cache";

/// Immutable only when the file name carries a content hash (`app.3f2a9c1b.js`,
/// `main-9be31a77c2.css`), so a changed file always gets a new URL. Everything
/// else, HTML included, is revalidated on every use.
pub fn cache_control(path: &str) -> &'static str {
    let name = path.rsplit('/').next().unwrap_or(path);
    let lower = name.to_ascii_lowercase();
    if lower.ends_with(".html") || lower.ends_with(".htm") {
        return CACHE_REVALIDATE;
    }
    // Skip the extension, and the first segment (the base name itself).
    let stem = name.rsplit_once('.').map_or(name, |(s, _)| s);
    if stem.split(['.', '-', '_']).skip(1).any(looks_like_hash) {
        CACHE_IMMUTABLE
    } else {
        CACHE_REVALIDATE
    }
}

/// 8-64 hex digits with at least one digit and one a-f letter, which rules out
/// dates ("20240101") and plain words ("feedback" is not hex anyway).
fn looks_like_hash(seg: &str) -> bool {
    (8..=64).contains(&seg.len())
        && seg.bytes().all(|b| b.is_ascii_hexdigit())
        && seg.bytes().any(|b| b.is_ascii_digit())
        && seg.bytes().any(|b| matches!(b, b'a'..=b'f' | b'A'..=b'F'))
}
