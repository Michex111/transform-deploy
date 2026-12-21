use std::time::Duration;
use transform_agent::{config::Config, host};

fn cfg() -> Config {
    Config {
        control_plane_url: "http://x".into(),
        agent_id: "a".into(),
        tls: None,
        docker_socket: None,
        state_dir: std::env::temp_dir(),
        heartbeat: std::time::Duration::from_secs(1),
        metrics_interval: std::time::Duration::ZERO,
        log_lines_per_sec: 0,
        exec: true,
        exec_idle: Duration::from_secs(1800),
        exec_max: Duration::from_secs(7200),
        private_ip: None,
        labels: Default::default(),
        sandboxes: true,
        sandbox_runtime: None,
    }
}

#[test]
fn the_host_reports_what_it_is() {
    let h = host::info(&cfg());
    assert!(h.cpus > 0, "cpus: {}", h.cpus);
    assert!(h.mem_total > 64 << 20, "mem_total: {}", h.mem_total);
    assert!(h.labels.is_empty());
}

#[test]
fn configured_address_and_labels_win() {
    let mut c = cfg();
    c.private_ip = Some("10.9.8.7".parse().unwrap());
    c.labels = [("pool".to_string(), "prod".to_string())].into();
    let h = host::info(&c);
    assert_eq!(h.private_ip, "10.9.8.7");
    assert_eq!(h.labels.get("pool").map(String::as_str), Some("prod"));
}

#[test]
fn a_detected_address_is_never_public() {
    let ip = host::info(&cfg()).private_ip;
    if !ip.is_empty() {
        assert!(transform_agent::isolation::is_private(ip.parse().unwrap()), "{ip}");
    }
}
