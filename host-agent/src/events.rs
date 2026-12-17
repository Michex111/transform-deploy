//! Container lifecycle events: crashes, out-of-memory kills, restarts and failing health checks.
//!
//! Docker's event stream says what happened to each managed container. Most of it is our own
//! doing (a deploy stops the old container, a stop command removes one), so the classifier
//! keeps just enough per-container state to tell a stop we asked for from one nobody asked for,
//! and reports only the second kind. Reports go out with `try_send` and are dropped when the
//! outbound queue is full, like metrics: a report must never hold up a command.
//!
//! Events are only watched while a control plane session is open, starting from "now". What
//! happened while disconnected is not replayed; the reconcile pass of the next `Hello` still
//! shows a container that is no longer running.

use crate::{
    dispatch::{message, Outbound},
    docker::{LABEL_APP, PREV_SUFFIX},
    pb::{agent_message::Payload as Out, container_event::Kind, ContainerEvent},
    Agent,
};
use futures::StreamExt;
use std::{collections::HashMap, sync::Arc, time::Duration};
use tokio::sync::mpsc::error::TrySendError;
use tokio_util::sync::CancellationToken;

/// At most one report per app and kind in this window; the rest are counted in `suppressed`.
pub const MIN_GAP: Duration = Duration::from_secs(5);
const MAX_TRACKED: usize = 4096;
const RESUBSCRIBE_MIN: Duration = Duration::from_secs(1);
const RESUBSCRIBE_MAX: Duration = Duration::from_secs(30);

/// One Docker event, reduced to what classification needs.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Raw {
    pub id: String,
    /// Container name; a container held aside during a deploy ends in `-PREV`.
    pub name: String,
    pub app: String,
    /// Docker's action, e.g. `die`, `oom`, `health_status: unhealthy`.
    pub action: String,
    pub signal: Option<String>,
    pub exit_code: Option<i64>,
    pub at_nanos: i64,
}

#[derive(Default)]
struct Seen {
    /// A `kill` we take to be a stop: a stop command, a deploy replacing it, a removal.
    stopping: bool,
    oom: bool,
    /// Died on its own and has not started again.
    died: bool,
}

/// Decides which Docker events are worth a report.
#[derive(Default)]
pub struct Classifier {
    seen: HashMap<String, Seen>,
}

/// Signals that do not end the process; sending one is not a stop.
fn ends_process(signal: Option<&str>) -> bool {
    // HUP, USR1, USR2 and WINCH are how operators ask a process to reload or rotate.
    !matches!(signal, Some("1" | "10" | "12" | "28" | "SIGHUP" | "SIGUSR1" | "SIGUSR2" | "SIGWINCH"))
}

impl Classifier {
    pub fn observe(&mut self, ev: &Raw) -> Option<ContainerEvent> {
        if ev.app.is_empty() || ev.id.is_empty() || ev.name.ends_with(PREV_SUFFIX) {
            return None;
        }
        if self.seen.len() >= MAX_TRACKED && !self.seen.contains_key(&ev.id) {
            self.seen.clear(); // a host with thousands of containers is not ours; start over rather than grow
        }
        let report = |kind: Kind, exit_code: i32| ContainerEvent {
            app: ev.app.clone(),
            kind: kind as i32,
            container_id: ev.id.clone(),
            ts_unix_nanos: ev.at_nanos,
            exit_code,
            suppressed: 0,
        };
        let s = self.seen.entry(ev.id.clone()).or_default();
        match ev.action.as_str() {
            "oom" => {
                s.oom = true;
                Some(report(Kind::Oom, 0))
            }
            "kill" => {
                if ends_process(ev.signal.as_deref()) {
                    s.stopping = true;
                }
                None
            }
            "die" => {
                if s.stopping {
                    self.seen.remove(&ev.id);
                    return None;
                }
                let oom = std::mem::take(&mut s.oom);
                s.died = true;
                // The kernel killing it already produced its own report.
                (!oom).then(|| report(Kind::Crashed, ev.exit_code.map_or(-1, |c| c.clamp(-1, i32::MAX as i64) as i32)))
            }
            // Docker restarted it: its own restart policy, or an operator. Some versions say
            // `restart`, all say `start`; whichever comes first reports, once.
            "restart" => {
                s.died = false;
                Some(report(Kind::Restarted, 0))
            }
            "start" => {
                if std::mem::take(&mut s.died) {
                    Some(report(Kind::Restarted, 0))
                } else {
                    None
                }
            }
            // An operator's stop: no restart is coming.
            "stop" => {
                s.died = false;
                None
            }
            "destroy" => {
                self.seen.remove(&ev.id);
                None
            }
            "health_status: unhealthy" => Some(report(Kind::Unhealthy, 0)),
            _ => None,
        }
    }
}

/// Keeps a crash loop from flooding the stream: one report per app and kind per `MIN_GAP`, with a
/// count of the ones left out on the next that goes through.
#[derive(Default)]
pub struct Limiter {
    last: HashMap<(String, i32), (i64, u32)>, // (time of the last report, left out since)
}

impl Limiter {
    pub fn admit(&mut self, mut ev: ContainerEvent) -> Option<ContainerEvent> {
        if self.last.len() >= MAX_TRACKED {
            self.last.clear();
        }
        let gap = MIN_GAP.as_nanos() as i64;
        let entry = self.last.entry((ev.app.clone(), ev.kind)).or_insert((i64::MIN, 0));
        if ev.ts_unix_nanos.saturating_sub(entry.0) < gap {
            entry.1 = entry.1.saturating_add(1);
            return None;
        }
        ev.suppressed = entry.1;
        *entry = (ev.ts_unix_nanos, 0);
        Some(ev)
    }
}

fn raw_from(m: bollard::models::EventMessage) -> Option<Raw> {
    use bollard::models::EventMessageTypeEnum::CONTAINER;
    if m.typ != Some(CONTAINER) {
        return None;
    }
    let actor = m.actor?;
    let attrs = actor.attributes.unwrap_or_default();
    Some(Raw {
        id: actor.id.unwrap_or_default(),
        name: attrs.get("name").cloned().unwrap_or_default(),
        app: attrs.get(LABEL_APP).cloned().unwrap_or_default(),
        action: m.action.unwrap_or_default(),
        signal: attrs.get("signal").cloned(),
        exit_code: attrs.get("exitCode").and_then(|c| c.parse().ok()),
        at_nanos: m.time_nano.or_else(|| m.time.map(|t| t.saturating_mul(1_000_000_000))).unwrap_or(0),
    })
}

fn now_secs() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

/// Watches until `cancel`, resubscribing if Docker's stream drops.
pub async fn run(agent: Arc<Agent>, tx: Outbound, cancel: CancellationToken) {
    let mut classifier = Classifier::default();
    let mut limiter = Limiter::default();
    let mut since = now_secs();
    let mut last_nanos = 0i64;
    let mut wait = RESUBSCRIBE_MIN;
    loop {
        let mut stream = std::pin::pin!(agent.docker.events(since));
        loop {
            let next = tokio::select! {
                _ = cancel.cancelled() => return,
                n = stream.next() => n,
            };
            match next {
                Some(Ok(m)) => {
                    wait = RESUBSCRIBE_MIN;
                    let Some(raw) = raw_from(m) else { continue };
                    // A resubscription replays from the last whole second: skip what we saw.
                    if raw.at_nanos != 0 && raw.at_nanos <= last_nanos {
                        continue;
                    }
                    last_nanos = last_nanos.max(raw.at_nanos);
                    since = since.max(raw.at_nanos / 1_000_000_000);
                    if let Some(ev) = classifier.observe(&raw).and_then(|e| limiter.admit(e)) {
                        match tx.try_send(message("", Out::ContainerEvent(ev))) {
                            Ok(()) => {}
                            Err(TrySendError::Full(_)) => tracing::debug!("outbound queue full; dropping a container event"),
                            Err(TrySendError::Closed(_)) => return,
                        }
                    }
                }
                Some(Err(e)) => {
                    tracing::warn!(error = %e, "docker event stream failed");
                    break;
                }
                None => {
                    tracing::warn!("docker event stream ended");
                    break;
                }
            }
        }
        tokio::select! {
            _ = cancel.cancelled() => return,
            _ = tokio::time::sleep(wait) => {}
        }
        wait = (wait * 2).min(RESUBSCRIBE_MAX);
    }
}
