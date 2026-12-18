//! Host and per-container metrics, pushed to the control plane on an interval.
//!
//! Collection never blocks the command path: reports go out with `try_send` and
//! are simply dropped when the outbound queue is full.

use crate::{
    dispatch::{message, Outbound},
    docker::ManagedContainer,
    pb::{agent_message::Payload as Out, ContainerMetrics, HostMetrics, Metrics},
    Agent,
};
use bollard::models::ContainerStatsResponse;
use futures::{stream, StreamExt};
use std::{sync::Arc, time::Duration};
use sysinfo::{Disks, System};
use tokio::sync::mpsc::error::TrySendError;
use tokio_util::sync::CancellationToken;

const STATS_CONCURRENCY: usize = 8;
const STATS_TIMEOUT: Duration = Duration::from_secs(8);

// ------------------------------------------------------------ pure calculations

/// Raw counters from one Docker stats sample (which carries the previous
/// sample alongside as `precpu_stats`).
#[derive(Debug, Default, Clone, PartialEq)]
pub struct RawSample {
    pub cpu_total: u64,
    pub pre_cpu_total: u64,
    pub cpu_system: u64,
    pub pre_cpu_system: u64,
    pub online_cpus: u32,
    pub mem_usage: u64,
    /// Reclaimable page cache; excluded from "used" the way `docker stats` does.
    pub mem_inactive: u64,
    /// The container's memory limit; Docker reports the host's memory when there is none.
    pub mem_limit: u64,
    pub net_rx: u64,
    pub net_tx: u64,
}

impl RawSample {
    pub fn from_response(r: &ContainerStatsResponse) -> Self {
        let total = |s: &Option<bollard::models::ContainerCpuStats>| {
            s.as_ref().and_then(|c| c.cpu_usage.as_ref()).and_then(|u| u.total_usage).unwrap_or(0)
        };
        let system = |s: &Option<bollard::models::ContainerCpuStats>| s.as_ref().and_then(|c| c.system_cpu_usage).unwrap_or(0);
        let mem = r.memory_stats.as_ref();
        let inactive = mem
            .and_then(|m| m.stats.as_ref())
            // cgroup v2, then the two cgroup v1 spellings.
            .and_then(|s| s.get("inactive_file").or_else(|| s.get("total_inactive_file")).or_else(|| s.get("cache")))
            .copied()
            .unwrap_or(0);
        let (net_rx, net_tx) = r
            .networks
            .iter()
            .flatten()
            .fold((0u64, 0u64), |(rx, tx), (_, n)| (rx.saturating_add(n.rx_bytes.unwrap_or(0)), tx.saturating_add(n.tx_bytes.unwrap_or(0))));
        Self {
            cpu_total: total(&r.cpu_stats),
            pre_cpu_total: total(&r.precpu_stats),
            cpu_system: system(&r.cpu_stats),
            pre_cpu_system: system(&r.precpu_stats),
            online_cpus: r.cpu_stats.as_ref().and_then(|c| c.online_cpus).unwrap_or(0),
            mem_usage: mem.and_then(|m| m.usage).unwrap_or(0),
            mem_inactive: inactive,
            mem_limit: mem.and_then(|m| m.limit).unwrap_or(0),
            net_rx,
            net_tx,
        }
    }

    pub fn cpu_pct(&self) -> f64 {
        cpu_percent(self.cpu_total, self.pre_cpu_total, self.cpu_system, self.pre_cpu_system, self.online_cpus)
    }

    pub fn mem_bytes(&self) -> u64 {
        mem_working_set(self.mem_usage, self.mem_inactive)
    }
}

/// Same formula as `docker stats`: the container's share of total CPU time
/// between two samples, scaled by core count (so 2 busy cores = 200%).
/// Returns 0 when there is no usable delta (first sample, counter reset).
pub fn cpu_percent(total: u64, pre_total: u64, system: u64, pre_system: u64, online_cpus: u32) -> f64 {
    let (Some(cpu_delta), Some(system_delta)) = (total.checked_sub(pre_total), system.checked_sub(pre_system)) else {
        return 0.0;
    };
    if system_delta == 0 || online_cpus == 0 {
        return 0.0;
    }
    cpu_delta as f64 / system_delta as f64 * f64::from(online_cpus) * 100.0
}

pub fn mem_working_set(usage: u64, inactive: u64) -> u64 {
    usage.saturating_sub(inactive)
}

#[derive(Debug, Clone, PartialEq)]
pub struct DiskInfo {
    pub mount: String,
    pub total: u64,
    pub available: u64,
}

/// `(used, total)` for the root filesystem, or for the largest disk when `/`
/// is not listed (e.g. some container and VM setups).
pub fn pick_disk(disks: &[DiskInfo]) -> Option<(u64, u64)> {
    let chosen = disks.iter().find(|d| d.mount == "/").or_else(|| disks.iter().max_by_key(|d| d.total))?;
    Some((chosen.total.saturating_sub(chosen.available), chosen.total))
}

// ------------------------------------------------------------ collection

pub struct Collector {
    sys: System,
}

impl Collector {
    /// CPU usage is a rate, so the first reading needs two refreshes apart.
    pub async fn new() -> Result<Self, sysinfo::Error> {
        let mut sys = System::new()?;
        sys.refresh_cpu_usage();
        tokio::time::sleep(sysinfo::MINIMUM_CPU_UPDATE_INTERVAL).await;
        Ok(Self { sys })
    }

    pub fn host(&mut self) -> HostMetrics {
        self.sys.refresh_cpu_usage();
        self.sys.refresh_memory();
        let disks: Vec<DiskInfo> = Disks::new_with_refreshed_list()
            .map(|list| {
                list.iter()
                    .map(|d| DiskInfo { mount: d.mount_point().to_string_lossy().into_owned(), total: d.total_space(), available: d.available_space() })
                    .collect()
            })
            .unwrap_or_default();
        let (disk_used, disk_total) = pick_disk(&disks).unwrap_or((0, 0));
        HostMetrics {
            cpu_pct: f64::from(self.sys.global_cpu_usage()),
            mem_used: self.sys.used_memory(),
            mem_total: self.sys.total_memory(),
            disk_used,
            disk_total,
            load1: System::load_average().map(|l| l.one).unwrap_or(0.0),
        }
    }

    pub async fn collect(&mut self, agent: &Agent) -> Metrics {
        let host = self.host();
        let containers = match agent.docker.list_managed().await {
            Ok(list) => container_metrics(agent, list).await,
            Err(e) => {
                tracing::debug!(error = %e, "no container metrics this round");
                Vec::new()
            }
        };
        Metrics { host: Some(host), containers }
    }
}

/// A named function, not an inline closure, so the spawned future stays `Send`.
async fn one_container(agent: &Agent, c: ManagedContainer) -> ContainerMetrics {
    let docker = &agent.docker;
    let mut m = ContainerMetrics { app: c.app.clone(), ..Default::default() };
    if let Ok(Some(info)) = docker.status(&c.id).await {
        m.restarts = info.restarts;
    }
    if c.state == "running" {
        // Docker needs ~1s to fill in the previous sample; bound the wait.
        match tokio::time::timeout(STATS_TIMEOUT, docker.stats_once(&c.id)).await {
            Ok(Ok(resp)) => {
                let raw = RawSample::from_response(&resp);
                m.cpu_pct = raw.cpu_pct();
                m.mem_bytes = raw.mem_bytes();
                m.mem_limit = raw.mem_limit;
                m.net_rx = raw.net_rx;
                m.net_tx = raw.net_tx;
            }
            Ok(Err(e)) => tracing::debug!(app = %c.app, error = %e, "stats failed"),
            Err(_) => tracing::debug!(app = %c.app, "stats timed out"),
        }
        if let Ok(mounts) = docker.volume_mounts(&c.id).await {
            for (name, path) in mounts.into_iter().filter(|(n, _)| n.starts_with(crate::isolation::VOLUME_PREFIX)) {
                if let Some(used) = crate::volume::VolumeDriver::usage(&agent.volumes, docker, &name, &c.id, &path).await {
                    m.volumes.push(crate::pb::VolumeUsage { name, used_bytes: used });
                }
            }
        }
    }
    m
}

async fn container_metrics(agent: &Agent, list: Vec<ManagedContainer>) -> Vec<ContainerMetrics> {
    // Futures are built up front so no closure is held across an await.
    let pending: Vec<_> = list.into_iter().map(|c| one_container(agent, c)).collect();
    let mut out: Vec<ContainerMetrics> = stream::iter(pending).buffer_unordered(STATS_CONCURRENCY).collect().await;
    out.sort_by(|a, b| a.app.cmp(&b.app));
    out
}

/// Reports once straight away, then every `metrics_interval`, until `cancel`.
pub async fn run(agent: Arc<Agent>, tx: Outbound, cancel: CancellationToken) {
    let every = agent.cfg.metrics_interval;
    if every.is_zero() {
        return;
    }
    let mut collector = match Collector::new().await {
        Ok(c) => c,
        Err(e) => {
            tracing::warn!(error = %e, "host metrics are not supported here; not reporting metrics");
            return;
        }
    };
    let mut tick = tokio::time::interval(every);
    tick.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            _ = cancel.cancelled() => return,
            _ = tick.tick() => {}
        }
        let metrics = tokio::select! {
            _ = cancel.cancelled() => return,
            m = collector.collect(&agent) => m,
        };
        match tx.try_send(message("", Out::Metrics(metrics))) {
            Ok(()) => {}
            Err(TrySendError::Full(_)) => tracing::debug!("outbound queue full; dropping a metrics report"),
            Err(TrySendError::Closed(_)) => return,
        }
    }
}
