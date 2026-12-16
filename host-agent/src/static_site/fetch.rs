//! Getting the artifact onto disk: download, checksum, and a defensive untar.

use crate::error::AgentError;
use futures::StreamExt;
use sha2::{Digest, Sha256};
use std::{
    io::{Read, Write},
    path::{Component, Path, PathBuf},
};
use tokio::io::AsyncWriteExt;
use tokio_util::sync::CancellationToken;

pub const MAX_ARTIFACT_BYTES: u64 = 2 * 1024 * 1024 * 1024;
pub const MAX_EXTRACTED_BYTES: u64 = 4 * 1024 * 1024 * 1024;
pub const MAX_ENTRIES: usize = 200_000;

/// Streams `url` to `dest`, hashing as it goes, and checks it against `expected_sha256`.
pub async fn download(url: &str, dest: &Path, expected_sha256: &str, cancel: &CancellationToken) -> Result<(), AgentError> {
    let client = reqwest::Client::builder()
        .connect_timeout(std::time::Duration::from_secs(15))
        .read_timeout(std::time::Duration::from_secs(60))
        .build()
        .map_err(|e| AgentError::Internal(e.to_string()))?;
    let resp = client
        .get(url)
        .send()
        .await
        .map_err(|e| AgentError::Internal(format!("download failed: {}", e.without_url())))?;
    if !resp.status().is_success() {
        return Err(AgentError::Internal(format!("download failed: server returned {}", resp.status())));
    }
    if resp.content_length().is_some_and(|n| n > MAX_ARTIFACT_BYTES) {
        return Err(AgentError::InvalidArgument("artifact is larger than the allowed maximum".into()));
    }

    let mut file = tokio::fs::File::create(dest).await.map_err(io_err)?;
    let mut hasher = Sha256::new();
    let mut total: u64 = 0;
    let mut body = resp.bytes_stream();
    while let Some(chunk) = body.next().await {
        if cancel.is_cancelled() {
            return Err(AgentError::Cancelled);
        }
        let chunk = chunk.map_err(|e| AgentError::Internal(format!("download failed: {}", e.without_url())))?;
        total += chunk.len() as u64;
        if total > MAX_ARTIFACT_BYTES {
            return Err(AgentError::InvalidArgument("artifact is larger than the allowed maximum".into()));
        }
        hasher.update(&chunk);
        file.write_all(&chunk).await.map_err(io_err)?;
    }
    file.flush().await.map_err(io_err)?;

    let got = hex::encode(hasher.finalize());
    if !got.eq_ignore_ascii_case(expected_sha256) {
        return Err(AgentError::InvalidArgument(format!("artifact sha256 mismatch: expected {expected_sha256}, got {got}")));
    }
    Ok(())
}

fn io_err(e: std::io::Error) -> AgentError {
    AgentError::Internal(format!("io error: {e}"))
}

/// A path from an archive, reduced to a safe relative path, or an error.
/// Rejects absolute paths, `..`, drive prefixes, and anything empty.
pub fn safe_rel_path(raw: &Path) -> Result<PathBuf, AgentError> {
    let mut out = PathBuf::new();
    for c in raw.components() {
        match c {
            Component::Normal(part) => out.push(part),
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => {
                return Err(AgentError::InvalidArgument(format!("unsafe path in archive: {}", raw.display())));
            }
        }
    }
    if out.as_os_str().is_empty() {
        return Err(AgentError::InvalidArgument(format!("empty path in archive: {:?}", raw.display())));
    }
    Ok(out)
}

/// Unpacks a `.tar.gz` of regular files and directories into `dest`.
/// Anything else (symlinks, hard links, devices) is refused, as are archives
/// that expand beyond the size or entry limits. Blocking; call from `spawn_blocking`.
pub fn extract(archive: &Path, dest: &Path, cancel: &CancellationToken) -> Result<usize, AgentError> {
    let file = std::fs::File::open(archive).map_err(io_err)?;
    let mut tar = tar::Archive::new(flate2::read::GzDecoder::new(file));
    let mut files = 0usize;
    let mut entries = 0usize;
    let mut written: u64 = 0;

    for entry in tar.entries().map_err(|e| AgentError::InvalidArgument(format!("not a valid tar.gz: {e}")))? {
        if cancel.is_cancelled() {
            return Err(AgentError::Cancelled);
        }
        let mut entry = entry.map_err(|e| AgentError::InvalidArgument(format!("corrupt archive: {e}")))?;
        entries += 1;
        if entries > MAX_ENTRIES {
            return Err(AgentError::InvalidArgument("archive has too many entries".into()));
        }
        let kind = entry.header().entry_type();
        let raw = entry.path().map_err(|e| AgentError::InvalidArgument(format!("bad path in archive: {e}")))?.into_owned();
        match kind {
            // PAX/GNU metadata entries are consumed by the tar crate itself.
            t if t.is_dir() => {
                let rel = match safe_rel_path(&raw) {
                    Ok(r) => r,
                    Err(_) if raw.components().all(|c| matches!(c, Component::CurDir)) => continue, // "./"
                    Err(e) => return Err(e),
                };
                std::fs::create_dir_all(dest.join(rel)).map_err(io_err)?;
            }
            t if t.is_file() => {
                let rel = safe_rel_path(&raw)?;
                let target = dest.join(&rel);
                if let Some(parent) = target.parent() {
                    std::fs::create_dir_all(parent).map_err(io_err)?;
                }
                // Never write through a pre-existing link or over a directory.
                if std::fs::symlink_metadata(&target).is_ok() {
                    return Err(AgentError::InvalidArgument(format!("duplicate entry in archive: {}", rel.display())));
                }
                let remaining = MAX_EXTRACTED_BYTES - written;
                let mut out = std::fs::OpenOptions::new().write(true).create_new(true).open(&target).map_err(io_err)?;
                let n = copy_limited(&mut entry, &mut out, remaining)?;
                written += n;
                files += 1;
            }
            other => {
                return Err(AgentError::InvalidArgument(format!(
                    "unsupported entry type {other:?} in archive: {}",
                    raw.display()
                )));
            }
        }
    }
    Ok(files)
}

fn copy_limited(from: &mut impl Read, to: &mut impl Write, limit: u64) -> Result<u64, AgentError> {
    let mut buf = [0u8; 64 * 1024];
    let mut total = 0u64;
    loop {
        let n = from.read(&mut buf).map_err(|e| AgentError::InvalidArgument(format!("corrupt archive: {e}")))?;
        if n == 0 {
            return Ok(total);
        }
        total += n as u64;
        if total > limit {
            return Err(AgentError::InvalidArgument("archive expands beyond the allowed size".into()));
        }
        to.write_all(&buf[..n]).map_err(io_err)?;
    }
}
