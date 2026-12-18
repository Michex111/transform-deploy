//! Persistent volumes: Docker named volumes that outlive containers. Only this agent's own volumes (the managed label)
//! are ever touched, and one is removed only when the control plane says so with `RemoveVolume`, never by a deploy.

use crate::{
    deploy::validate_app,
    dispatch::Ctx,
    docker::{DockerError, Engine, LABEL_APP, LABEL_MANAGED},
    error::AgentError,
    isolation::volume_name,
    pb::{CommandResult, RemoveVolume},
};
use std::{
    collections::HashMap,
    sync::Mutex,
    time::{Duration, Instant},
};

/// What a volume driver does. The local driver is the one there is; a driver with hard quotas would apply `size_bytes` in
/// `ensure` and report the same usage.
pub trait VolumeDriver: Send + Sync {
    /// "local": usage is measured and reported, and the limit is a soft one the control plane watches.
    fn kind(&self) -> &'static str;
    /// Makes the volume if it is missing. An existing volume must be ours.
    fn ensure(&self, docker: &Engine, name: &str, app: &str, size_bytes: u64) -> impl std::future::Future<Output = Result<(), AgentError>> + Send;
    /// Bytes the volume holds, mounted at `mount_path` in `container`, or `None` when they cannot be measured.
    fn usage(&self, docker: &Engine, name: &str, container: &str, mount_path: &str) -> impl std::future::Future<Output = Option<u64>> + Send;
    /// Deletes the volume. A volume that is already gone is fine; one in use is refused.
    fn remove(&self, docker: &Engine, name: &str) -> impl std::future::Future<Output = Result<(), AgentError>> + Send;
}

/// How long a measurement is reused: measuring walks the whole volume.
const USAGE_TTL: Duration = Duration::from_secs(10);
/// The most files a walk of the volume's directory visits before it gives up (and the exec path is tried).
const WALK_LIMIT: usize = 2_000_000;

#[derive(Default)]
pub struct LocalDriver {
    seen: Mutex<HashMap<String, (Instant, u64)>>,
}

impl LocalDriver {
    fn cached(&self, name: &str) -> Option<u64> {
        let seen = self.seen.lock().unwrap();
        seen.get(name).filter(|(at, _)| at.elapsed() < USAGE_TTL).map(|(_, n)| *n)
    }

    fn remember(&self, name: &str, bytes: u64) {
        self.seen.lock().unwrap().insert(name.to_string(), (Instant::now(), bytes));
    }

    fn forget(&self, name: &str) {
        self.seen.lock().unwrap().remove(name);
    }
}

/// Disk blocks used under `dir`, not following links. `None` when it cannot be read (as a user that is not root cannot read
/// Docker's directory) or has too many files.
fn walk(dir: &std::path::Path) -> Option<u64> {
    use std::os::unix::fs::MetadataExt;
    let mut total = 0u64;
    let mut files = 0usize;
    let mut stack = vec![dir.to_path_buf()];
    while let Some(d) = stack.pop() {
        let entries = std::fs::read_dir(&d).ok()?;
        for e in entries {
            let e = e.ok()?;
            let md = e.metadata().ok()?;
            files += 1;
            if files > WALK_LIMIT {
                return None;
            }
            total += md.blocks() * 512;
            if md.is_dir() {
                stack.push(e.path());
            }
        }
    }
    Some(total)
}

/// The same measure from inside the container, for an agent that cannot read Docker's directory.
async fn du_in_container(docker: &Engine, container: &str, mount_path: &str) -> Option<u64> {
    let out = docker.exec_output(container, vec!["du".into(), "-sk".into(), "-x".into(), mount_path.into()]).await.ok()?;
    let kib: u64 = out.split_whitespace().next()?.parse().ok()?;
    Some(kib * 1024)
}

impl VolumeDriver for LocalDriver {
    fn kind(&self) -> &'static str {
        "local"
    }

    async fn ensure(&self, docker: &Engine, name: &str, app: &str, _size_bytes: u64) -> Result<(), AgentError> {
        volume_name(name)?;
        validate_app(app)?;
        match docker.volume(name).await? {
            Some((labels, _)) if labels.get(LABEL_MANAGED).is_some_and(|v| v == "true") => Ok(()),
            Some(_) => Err(AgentError::AlreadyExists(format!("volume {name} exists but is not managed by this agent; refusing to use it"))),
            None => {
                let labels = HashMap::from([(LABEL_MANAGED.to_string(), "true".to_string()), (LABEL_APP.to_string(), app.to_string())]);
                match docker.volume_create(name, labels).await {
                    Ok(()) => Ok(()),
                    // Two deploys of one app are serialised, so a second maker is another agent's volume of this name.
                    Err(e) => match docker.volume(name).await? {
                        Some((l, _)) if l.get(LABEL_MANAGED).is_some_and(|v| v == "true") => Ok(()),
                        _ => Err(e.into()),
                    },
                }
            }
        }
    }

    async fn usage(&self, docker: &Engine, name: &str, container: &str, mount_path: &str) -> Option<u64> {
        if let Some(n) = self.cached(name) {
            return Some(n);
        }
        let (_, mountpoint) = docker.volume(name).await.ok()??;
        let dir = std::path::PathBuf::from(mountpoint);
        let walked = tokio::task::spawn_blocking(move || walk(&dir)).await.ok().flatten();
        let bytes = match walked {
            Some(n) => n,
            None => du_in_container(docker, container, mount_path).await?,
        };
        self.remember(name, bytes);
        Some(bytes)
    }

    async fn remove(&self, docker: &Engine, name: &str) -> Result<(), AgentError> {
        volume_name(name)?;
        self.forget(name);
        match docker.volume(name).await? {
            None => Ok(()),
            Some((labels, _)) if !labels.get(LABEL_MANAGED).is_some_and(|v| v == "true") => {
                Err(AgentError::AlreadyExists(format!("volume {name} exists but is not managed by this agent; refusing to remove it")))
            }
            Some(_) => match docker.volume_remove(name).await {
                Ok(()) | Err(DockerError::NotFound(_)) => Ok(()),
                Err(e) => Err(AgentError::InvalidArgument(format!("volume {name} was not removed: {e}"))),
            },
        }
    }
}

pub async fn remove_volume(ctx: &Ctx, req: RemoveVolume) -> Result<CommandResult, AgentError> {
    ctx.agent.volumes.remove(&ctx.agent.docker, &req.name).await?;
    Ok(CommandResult { summary: format!("removed volume {}", req.name), detail: None })
}
