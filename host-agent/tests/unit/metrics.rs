use bollard::models::{
    ContainerCpuStats, ContainerCpuUsage, ContainerMemoryStats, ContainerNetworkStats, ContainerStatsResponse,
};
use std::collections::HashMap;
use transform_agent::metrics::*;

fn approx(a: f64, b: f64) -> bool {
    (a - b).abs() < 1e-9
}

#[test]
fn cpu_percent_matches_the_docker_stats_formula() {
    // 100 ticks of container time out of 1000 system ticks on 4 cores = 40%.
    assert!(approx(cpu_percent(200, 100, 5_000, 4_000, 4), 40.0));
    // Saturating one of one core is 100%.
    assert!(approx(cpu_percent(1_000, 0, 1_000, 0, 1), 100.0));
    // Two busy cores of four read as 200%, as `docker stats` does.
    assert!(approx(cpu_percent(500, 0, 1_000, 0, 4), 200.0));
    // Idle.
    assert!(approx(cpu_percent(100, 100, 2_000, 1_000, 4), 0.0));
}

#[test]
fn cpu_percent_is_zero_without_a_usable_delta() {
    assert_eq!(cpu_percent(100, 0, 1_000, 1_000, 4), 0.0, "no system delta");
    assert_eq!(cpu_percent(100, 0, 1_000, 0, 0), 0.0, "no cpus reported");
    assert_eq!(cpu_percent(0, 0, 0, 0, 4), 0.0, "first sample, all zero");
    assert_eq!(cpu_percent(50, 100, 2_000, 1_000, 4), 0.0, "container counter went backwards");
    assert_eq!(cpu_percent(200, 100, 500, 1_000, 4), 0.0, "system counter went backwards");
}

#[test]
fn memory_working_set_excludes_reclaimable_cache() {
    assert_eq!(mem_working_set(1_000, 300), 700);
    assert_eq!(mem_working_set(1_000, 0), 1_000);
    assert_eq!(mem_working_set(100, 300), 0, "never underflows");
}

fn disk(mount: &str, total: u64, available: u64) -> DiskInfo {
    DiskInfo { mount: mount.into(), total, available }
}

#[test]
fn disk_selection() {
    let disks = [disk("/boot", 9_000, 1_000), disk("/", 1_000, 400), disk("/data", 5_000, 5_000)];
    assert_eq!(pick_disk(&disks), Some((600, 1_000)), "root wins even though it is not the largest");

    let no_root = [disk("/boot", 100, 10), disk("/data", 5_000, 1_000)];
    assert_eq!(pick_disk(&no_root), Some((4_000, 5_000)), "falls back to the largest disk");

    assert_eq!(pick_disk(&[]), None);
    assert_eq!(pick_disk(&[disk("/", 100, 500)]), Some((0, 100)), "available above total saturates");
}

fn cpu(total: u64, system: u64, cpus: u32) -> Option<ContainerCpuStats> {
    Some(ContainerCpuStats {
        cpu_usage: Some(ContainerCpuUsage { total_usage: Some(total), ..Default::default() }),
        system_cpu_usage: Some(system),
        online_cpus: Some(cpus),
        ..Default::default()
    })
}

fn net(rx: u64, tx: u64) -> ContainerNetworkStats {
    ContainerNetworkStats { rx_bytes: Some(rx), tx_bytes: Some(tx), ..Default::default() }
}

fn mem(usage: u64, stats: &[(&str, u64)]) -> Option<ContainerMemoryStats> {
    Some(ContainerMemoryStats {
        usage: Some(usage),
        limit: Some(2_000),
        stats: Some(stats.iter().map(|(k, v)| (k.to_string(), *v)).collect::<HashMap<_, _>>()),
        ..Default::default()
    })
}

#[test]
fn sample_is_read_from_a_docker_response() {
    let resp = ContainerStatsResponse {
        cpu_stats: cpu(200, 5_000, 4),
        precpu_stats: cpu(100, 4_000, 4),
        memory_stats: mem(1_000, &[("inactive_file", 250), ("anon", 700)]),
        networks: Some(HashMap::from([("eth0".to_string(), net(10, 20)), ("eth1".to_string(), net(1, 2))])),
        ..Default::default()
    };
    let raw = RawSample::from_response(&resp);
    assert_eq!(
        raw,
        RawSample {
            cpu_total: 200,
            pre_cpu_total: 100,
            cpu_system: 5_000,
            pre_cpu_system: 4_000,
            online_cpus: 4,
            mem_usage: 1_000,
            mem_inactive: 250,
            mem_limit: 2_000,
            net_rx: 11,
            net_tx: 22,
        }
    );
    assert!(approx(raw.cpu_pct(), 40.0));
    assert_eq!(raw.mem_bytes(), 750);
}

#[test]
fn inactive_memory_key_falls_back_across_cgroup_versions() {
    let sample = |stats: &[(&str, u64)]| {
        RawSample::from_response(&ContainerStatsResponse { memory_stats: mem(1_000, stats), ..Default::default() }).mem_inactive
    };
    assert_eq!(sample(&[("inactive_file", 5), ("total_inactive_file", 6), ("cache", 7)]), 5, "cgroup v2 first");
    assert_eq!(sample(&[("total_inactive_file", 6), ("cache", 7)]), 6, "then v1 total_inactive_file");
    assert_eq!(sample(&[("cache", 7)]), 7, "then v1 cache");
    assert_eq!(sample(&[("anon", 9)]), 0, "none present");
}

#[test]
fn an_empty_response_reads_as_zeros() {
    let raw = RawSample::from_response(&ContainerStatsResponse::default());
    assert_eq!(raw, RawSample::default());
    assert_eq!((raw.cpu_pct(), raw.mem_bytes()), (0.0, 0));
}
