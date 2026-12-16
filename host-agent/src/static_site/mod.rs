//! `DeployStaticSite`: artifact -> verified, extracted, hashed -> synced to S3.
//!
//! Remote state is one manifest (`.transform-manifest.json`, path -> blake3)
//! beside the files. A deploy uploads only new or changed files, assets before
//! HTML so a page never points at an asset that is not there yet, deletes files
//! that left the site, and writes the manifest last. If anything fails before
//! that final write the manifest still describes the previous deploy, so a retry
//! converges.

pub mod fetch;
pub mod hash;
pub mod store;

use crate::{
    deploy::validate_app,
    dispatch::{message, Ctx},
    error::AgentError,
    pb::{agent_message::Payload as Out, command_result::Detail, *},
};
use futures::{stream, StreamExt};
use hash::{cache_control, content_type, diff, LocalFile, Manifest, CACHE_REVALIDATE, MANIFEST_NAME};
use std::collections::BTreeMap;
use store::{ObjectMeta, S3Store, Store};
use tokio_util::sync::CancellationToken;

const UPLOAD_CONCURRENCY: usize = 16;
const PROGRESS_EVERY: usize = 10;

pub struct Plan {
    site: String,
    url: String,
    sha256: String,
    target: S3Target,
}

impl Plan {
    /// The normalized key prefix inside the bucket (no leading or trailing `/`).
    pub fn prefix(&self) -> &str {
        &self.target.prefix
    }

    pub fn from_request(req: &DeployStaticSite) -> Result<Self, AgentError> {
        validate_app(&req.site).map_err(|_| {
            AgentError::InvalidArgument(format!("site {:?} must be 1-63 chars of a-z, 0-9, '_', '.', '-' and start with a letter or digit", req.site))
        })?;
        let url = reqwest::Url::parse(&req.artifact_url)
            .map_err(|e| AgentError::InvalidArgument(format!("artifact_url: {e}")))?;
        if !matches!(url.scheme(), "http" | "https") {
            return Err(AgentError::InvalidArgument("artifact_url must be http or https".into()));
        }
        if req.sha256.len() != 64 || !req.sha256.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Err(AgentError::InvalidArgument("sha256 must be 64 hex characters".into()));
        }
        let mut target = req.target.clone().unwrap_or_default();
        if target.bucket.is_empty() {
            return Err(AgentError::InvalidArgument("target.bucket is required".into()));
        }
        if !target.endpoint.is_empty() {
            let ok = reqwest::Url::parse(&target.endpoint).is_ok_and(|u| matches!(u.scheme(), "http" | "https"));
            if !ok {
                return Err(AgentError::InvalidArgument("target.endpoint must be an http(s) URL".into()));
            }
        }
        target.prefix = store::normalize_prefix(&target.prefix);
        if target.prefix.split('/').any(|s| (s.is_empty() && !target.prefix.is_empty()) || s == "." || s == "..") {
            return Err(AgentError::InvalidArgument("target.prefix has an empty, '.' or '..' segment".into()));
        }
        Ok(Self { site: req.site.clone(), url: req.artifact_url.clone(), sha256: req.sha256.to_ascii_lowercase(), target })
    }
}

pub async fn deploy_static_site(ctx: &Ctx, req: DeployStaticSite) -> Result<CommandResult, AgentError> {
    let plan = Plan::from_request(&req)?;
    let _guard = ctx.agent.lock_app(&format!("site:{}", plan.site)).await;
    let store = S3Store::connect(&plan.target).await;
    // Dropping `run` on cancel is safe: nothing is final until the manifest write.
    tokio::select! {
        _ = ctx.cancel.cancelled() => Err(AgentError::Cancelled),
        r = run(ctx, &plan, &store) => r,
    }
}

async fn run(ctx: &Ctx, plan: &Plan, store: &impl Store) -> Result<CommandResult, AgentError> {
    let scratch = ctx.agent.cfg.state_dir.join("tmp");
    std::fs::create_dir_all(&scratch).map_err(|e| AgentError::Internal(format!("creating {}: {e}", scratch.display())))?;
    let work = tempfile::Builder::new()
        .prefix("site-")
        .tempdir_in(&scratch)
        .map_err(|e| AgentError::Internal(format!("creating work dir: {e}")))?;
    let archive = work.path().join("artifact.tar.gz");
    let site_dir = work.path().join("site");
    std::fs::create_dir(&site_dir).map_err(|e| AgentError::Internal(e.to_string()))?;

    ctx.progress("downloading", &plan.url).await;
    fetch::download(&plan.url, &archive, &plan.sha256, &ctx.cancel).await?;

    ctx.progress("extracting", "").await;
    let (a, d, c) = (archive.clone(), site_dir.clone(), ctx.cancel.clone());
    let extracted = blocking(move || fetch::extract(&a, &d, &c)).await?;

    ctx.progress("hashing", &format!("{extracted} files")).await;
    let (d, c) = (site_dir.clone(), ctx.cancel.clone());
    let files = blocking(move || hash::hash_dir(&d, &c)).await?;
    if files.is_empty() {
        // Syncing nothing would delete the whole site; refuse.
        return Err(AgentError::InvalidArgument("artifact contains no files".into()));
    }

    let tx = ctx.tx.clone();
    let request_id = ctx.request_id.clone();
    let on_progress = move |phase: &str, detail: &str| {
        // Advisory only: if the channel is full, skip rather than slow the upload.
        let _ = tx.try_send(message(&request_id, Out::Progress(Progress { phase: phase.into(), detail: detail.into() })));
    };
    let stats = sync(store, &files, &ctx.cancel, &on_progress).await?;

    Ok(CommandResult {
        summary: format!("{}: {} uploaded, {} deleted, {} unchanged", plan.site, stats.uploaded, stats.deleted, stats.unchanged),
        detail: Some(Detail::StaticSite(StaticSiteResult {
            uploaded: stats.uploaded as u32,
            deleted: stats.deleted as u32,
            unchanged: stats.unchanged as u32,
        })),
    })
}

async fn blocking<T: Send + 'static>(f: impl FnOnce() -> Result<T, AgentError> + Send + 'static) -> Result<T, AgentError> {
    tokio::task::spawn_blocking(f).await.map_err(|e| AgentError::Internal(format!("worker failed: {e}")))?
}

#[derive(Debug, Default, PartialEq)]
pub struct SyncStats {
    pub uploaded: usize,
    pub deleted: usize,
    pub unchanged: usize,
}

fn is_html(path: &str) -> bool {
    let p = path.to_ascii_lowercase();
    p.ends_with(".html") || p.ends_with(".htm")
}

/// A named function rather than an inline `async move` closure, which trips
/// rustc's "Send is not general enough" once the stream is spawned.
async fn upload_one<S: Store>(store: &S, files: &BTreeMap<String, LocalFile>, path: &str) -> Result<(), AgentError> {
    let meta = ObjectMeta { content_type: content_type(path), cache_control: cache_control(path).to_string() };
    store.put_file(path, &files[path].abs, &meta).await
}

/// Brings the store in line with `files`. See the module docs for ordering.
pub async fn sync<S: Store, F: Fn(&str, &str) + Sync>(
    store: &S,
    files: &BTreeMap<String, LocalFile>,
    cancel: &CancellationToken,
    on_progress: &F,
) -> Result<SyncStats, AgentError> {
    let old = match store.get(MANIFEST_NAME).await? {
        None => BTreeMap::new(),
        Some(bytes) => match serde_json::from_slice::<Manifest>(&bytes) {
            Ok(m) => m.files,
            Err(e) => {
                // Without a trustworthy record we can still upload everything;
                // we just can't know what to delete.
                tracing::warn!(error = %e, "remote manifest is unreadable; uploading everything and skipping deletes");
                BTreeMap::new()
            }
        },
    };
    let plan = diff(&old, files);
    let total = plan.upload.len();
    on_progress("diffing", &format!("{total} to upload, {} unchanged, {} to delete", plan.unchanged, plan.delete.len()));

    let (html, assets): (Vec<&String>, Vec<&String>) = plan.upload.iter().partition(|p| is_html(p));
    let mut done = 0usize;
    for group in [assets, html] {
        // Build the futures up front so no closure is held across an await.
        let pending: Vec<_> = group.into_iter().map(|path| upload_one(store, files, path)).collect();
        let mut uploads = stream::iter(pending).buffer_unordered(UPLOAD_CONCURRENCY);
        while let Some(result) = uploads.next().await {
            if cancel.is_cancelled() {
                return Err(AgentError::Cancelled);
            }
            result?;
            done += 1;
            if done.is_multiple_of(PROGRESS_EVERY) || done == total {
                on_progress("uploading", &format!("{done}/{total}"));
            }
        }
    }

    // Deletes go before the manifest write so a failure here leaves the old
    // manifest in place and the next deploy retries them.
    if !plan.delete.is_empty() {
        on_progress("deleting", &format!("{} files", plan.delete.len()));
        store.delete_many(&plan.delete).await?;
    }

    let manifest = serde_json::to_vec_pretty(&Manifest::from_local(files)).map_err(|e| AgentError::Internal(e.to_string()))?;
    let meta = ObjectMeta { content_type: "application/json".into(), cache_control: CACHE_REVALIDATE.into() };
    store.put_bytes(MANIFEST_NAME, manifest, &meta).await?;

    Ok(SyncStats { uploaded: total, deleted: plan.delete.len(), unchanged: plan.unchanged })
}
