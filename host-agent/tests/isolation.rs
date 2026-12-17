//! What the agent does to containers for a multi-tenant host, against the real Docker daemon.
//! Opt in with: DOCKER_TESTS=1 cargo test --test isolation -- --ignored
//! Only touches containers named transform-agent-it-* and networks named transform-net-agent-it-*.

mod support;

use std::{process::Command, time::Duration};
use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, command_result::Detail, control_message::Payload as In, *},
    Agent,
};

fn enabled() -> bool {
    std::env::var("DOCKER_TESTS").is_ok_and(|v| v == "1")
}

fn docker(args: &[&str]) -> String {
    let o = Command::new("docker").args(args).output().unwrap();
    String::from_utf8_lossy(&o.stdout).trim().to_string() + &String::from_utf8_lossy(&o.stderr)
}

fn free_port() -> u16 {
    std::net::TcpListener::bind("127.0.0.1:0").unwrap().local_addr().unwrap().port()
}

/// Removes this test's containers and networks even when an assertion fails.
struct Cleanup {
    apps: Vec<String>,
    networks: Vec<String>,
}
impl Drop for Cleanup {
    fn drop(&mut self) {
        for app in &self.apps {
            for name in [format!("transform-{app}"), format!("transform-{app}-PREV")] {
                let _ = Command::new("docker").args(["rm", "-f", &name]).output();
            }
        }
        for n in &self.networks {
            let _ = Command::new("docker").args(["network", "rm", n]).output();
        }
    }
}

struct World {
    cp: FakeCp,
    shutdown: CancellationToken,
    cleanup: Cleanup,
    tag: String,
    state_dir: std::path::PathBuf,
}

impl World {
    async fn start(tag: &str) -> Self {
        let mut cp = FakeCp::start(None).await;
        let cfg = test_config(cp.addr);
        let state_dir = cfg.state_dir.clone();
        let shutdown = CancellationToken::new();
        tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
        cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
        Self { cp, shutdown, cleanup: Cleanup { apps: vec![], networks: vec![] }, tag: format!("{tag}-{}", std::process::id()), state_dir }
    }

    fn app(&mut self, name: &str) -> String {
        let app = format!("agent-it-{}-{name}", self.tag);
        self.cleanup.apps.push(app.clone());
        app
    }

    /// The group name, and the Docker network the agent will make for it.
    fn group(&mut self, name: &str) -> String {
        let g = format!("agent-it-{}-{name}", self.tag);
        self.cleanup.networks.push(format!("transform-net-{g}"));
        g
    }

    async fn run(&mut self, id: &str, p: In) -> Out {
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(p) }).await;
        self.cp.recv_where(120, |o| matches!(o, Out::Result(_) | Out::Error(_))).await.payload.unwrap()
    }

    async fn deploy(&mut self, id: &str, d: DeployContainer) -> DeployResult {
        match self.run(id, In::DeployContainer(d)).await {
            Out::Result(CommandResult { detail: Some(Detail::Deploy(r)), .. }) => r,
            other => panic!("deploy {id}: {other:?}"),
        }
    }

    async fn refused(&mut self, id: &str, d: DeployContainer) -> CommandError {
        match self.run(id, In::DeployContainer(d)).await {
            Out::Error(e) => e,
            other => panic!("deploy {id} should have failed: {other:?}"),
        }
    }
}

impl Drop for World {
    fn drop(&mut self) {
        self.shutdown.cancel();
        std::fs::remove_dir_all(&self.state_dir).ok();
    }
}

fn nginx(app: &str, port: u16) -> DeployContainer {
    DeployContainer {
        app: app.into(),
        image: "nginx:alpine".into(),
        ports: vec![PortMapping { host_port: port.into(), container_port: 80, host_ip: "127.0.0.1".into() }],
        ..Default::default()
    }
}

fn inspect(app: &str, format: &str) -> String {
    docker(&["inspect", "-f", format, &format!("transform-{app}")])
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn limits_hardening_labels_and_network_are_applied() {
    if !enabled() {
        return;
    }
    let mut w = World::start("limits").await;
    let app = w.app("a");
    let group = w.group("g");
    let mut d = nginx(&app, free_port());
    d.resources = Some(Resources { nano_cpus: 500_000_000, memory_bytes: 128 << 20, pids_limit: 300 });
    d.network = group.clone();
    d.labels = [("team".to_string(), "payments".to_string())].into();
    w.deploy("d1", d).await;

    assert_eq!(inspect(&app, "{{.HostConfig.NanoCpus}}"), "500000000");
    assert_eq!(inspect(&app, "{{.HostConfig.Memory}}"), (128u64 << 20).to_string());
    assert_eq!(inspect(&app, "{{.HostConfig.MemorySwap}}"), (128u64 << 20).to_string(), "no swap");
    assert_eq!(inspect(&app, "{{.HostConfig.PidsLimit}}"), "300");
    assert!(inspect(&app, "{{.HostConfig.SecurityOpt}}").contains("no-new-privileges"));
    let dropped = inspect(&app, "{{.HostConfig.CapDrop}}");
    for cap in ["NET_RAW", "MKNOD", "SYS_CHROOT", "AUDIT_WRITE", "SETFCAP"] {
        assert!(dropped.contains(cap), "{cap} not dropped: {dropped}");
    }
    assert_eq!(inspect(&app, r#"{{index .Config.Labels "team"}}"#), "payments");
    assert_eq!(inspect(&app, r#"{{index .Config.Labels "transform.managed"}}"#), "true");
    // The network exists, is ours, and the container is on it under its app name.
    let net = format!("transform-net-{group}");
    assert_eq!(docker(&["network", "inspect", "-f", r#"{{index .Labels "transform.managed"}}"#, &net]), "true");
    assert!(inspect(&app, "{{json .NetworkSettings.Networks}}").contains(&net));
    assert!(inspect(&app, "{{json .NetworkSettings.Networks}}").contains(&format!(r#""Aliases":["{app}""#)), "alias");

    // What the kernel enforces: the memory limit shows in the container's own cgroup, and the
    // bounding set of capabilities (which no process in the container can regain) lacks the dropped ones.
    let mem = docker(&["exec", &format!("transform-{app}"), "sh", "-c", "cat /sys/fs/cgroup/memory.max 2>/dev/null || cat /sys/fs/cgroup/memory/memory.limit_in_bytes"]);
    assert_eq!(mem.trim(), (128u64 << 20).to_string());
    let caps = docker(&["exec", &format!("transform-{app}"), "sh", "-c", "grep CapBnd /proc/1/status"]);
    let bounding = u64::from_str_radix(caps.split_whitespace().last().unwrap(), 16).unwrap();
    for (name, bit) in [("NET_RAW", 13), ("MKNOD", 27), ("SYS_CHROOT", 18), ("AUDIT_WRITE", 29), ("SETFCAP", 31)] {
        assert_eq!(bounding >> bit & 1, 0, "{name} is still in the bounding set: {caps}");
    }
    assert_eq!(bounding >> 10 & 1, 1, "NET_BIND_SERVICE must stay: applications bind low ports: {caps}");
    let status = docker(&["exec", &format!("transform-{app}"), "sh", "-c", "grep NoNewPrivs /proc/self/status"]);
    assert!(status.contains('1'), "{status}");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn groups_cannot_reach_each_other_but_a_group_can() {
    if !enabled() {
        return;
    }
    let mut w = World::start("net").await;
    let (a1, a2, b1) = (w.app("a1"), w.app("a2"), w.app("b1"));
    let (ga, gb) = (w.group("ga"), w.group("gb"));
    for (id, app, g) in [("d1", &a1, &ga), ("d2", &a2, &ga), ("d3", &b1, &gb)] {
        let mut d = nginx(app, free_port());
        d.network = g.clone();
        w.deploy(id, d).await;
    }
    let get = |from: &str, target: &str| docker(&["exec", &format!("transform-{from}"), "wget", "-q", "-T", "3", "-O", "-", &format!("http://{target}/")]);

    // Same group: reachable by app name.
    assert!(get(&a1, &a2).contains("nginx"), "a1 -> a2 (same group) failed: {}", get(&a1, &a2));
    // Another group: not by name, and not by address either.
    assert!(!get(&a1, &b1).contains("nginx"), "a1 reached b1 by name");
    let b_ip = docker(&["inspect", "-f", &format!("{{{{(index .NetworkSettings.Networks \"transform-net-{gb}\").IPAddress}}}}"), &format!("transform-{b1}")]);
    assert!(b_ip.contains('.'), "{b_ip}");
    assert!(!get(&a1, &b_ip).contains("nginx"), "a1 reached b1 at {b_ip}");
    // And the other way round.
    assert!(!get(&b1, &a1).contains("nginx"));
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn two_deploys_into_a_new_group_at_once_share_one_network() {
    if !enabled() {
        return;
    }
    let mut w = World::start("race").await;
    let (x, y) = (w.app("x"), w.app("y"));
    let g = w.group("g");
    let (mut dx, mut dy) = (nginx(&x, free_port()), nginx(&y, free_port()));
    dx.network = g.clone();
    dy.network = g.clone();
    w.cp.send(ControlMessage { request_id: "x".into(), payload: Some(In::DeployContainer(dx)) }).await;
    w.cp.send(ControlMessage { request_id: "y".into(), payload: Some(In::DeployContainer(dy)) }).await;
    let mut done = 0;
    while done < 2 {
        let m = w.cp.recv_where(120, |o| matches!(o, Out::Result(_) | Out::Error(_))).await;
        assert!(matches!(m.payload, Some(Out::Result(_))), "{m:?}");
        done += 1;
    }
    let n = docker(&["network", "ls", "--filter", &format!("name=transform-net-{g}"), "--format", "{{.Name}}"]);
    assert_eq!(n.lines().count(), 1, "{n}");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn ports_are_published_only_on_the_address_asked_for_and_health_checks_use_it() {
    if !enabled() {
        return;
    }
    let mut w = World::start("bind").await;
    let app = w.app("a");
    let port = free_port();
    let mut d = nginx(&app, port);
    // 127.0.0.2 is on this machine but is not 127.0.0.1: only a probe that goes there can pass.
    d.ports[0].host_ip = "127.0.0.2".into();
    d.health = Some(HealthCheck {
        check: Some(health_check::Check::Http(HttpCheck { port: 0, path: "/".into(), expect_status: 200 })),
        timeout_secs: 20,
        interval_secs: 1,
    });
    w.deploy("d1", d).await;
    assert!(tokio::net::TcpStream::connect(("127.0.0.2", port)).await.is_ok(), "not published on 127.0.0.2");
    assert!(tokio::net::TcpStream::connect(("127.0.0.1", port)).await.is_err(), "also published on 127.0.0.1");
    let bound = docker(&["port", &format!("transform-{app}"), "80/tcp"]);
    assert_eq!(bound.trim(), format!("127.0.0.2:{port}"));
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn bad_requests_are_refused_before_anything_is_touched() {
    if !enabled() {
        return;
    }
    let mut w = World::start("bad").await;
    let app = w.app("a");
    let g = w.group("g");
    let mut cases: Vec<(&str, DeployContainer)> = vec![];
    let mut d = nginx(&app, free_port());
    d.labels = [("transform.managed".to_string(), "false".to_string())].into();
    cases.push(("reserved label", d));
    let mut d = nginx(&app, free_port());
    d.network = "Not Valid".into();
    cases.push(("network name", d));
    let mut d = nginx(&app, free_port());
    d.ports[0].host_ip = "not-an-ip".into();
    cases.push(("host_ip", d));
    let mut d = nginx(&app, free_port());
    d.resources = Some(Resources { nano_cpus: 0, memory_bytes: 1000, pids_limit: 0 });
    cases.push(("tiny memory", d));
    for (i, (what, mut d)) in cases.into_iter().enumerate() {
        d.network = if d.network.is_empty() { g.clone() } else { d.network };
        let e = w.refused(&format!("b{i}"), d).await;
        assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::InvalidArgument, "{what}: {e:?}");
    }
    assert!(!docker(&["ps", "-a", "--filter", &format!("name=transform-{app}"), "--format", "{{.Names}}"]).contains(&app));
    assert!(docker(&["network", "ls", "--filter", &format!("name=transform-net-{g}"), "--format", "{{.Name}}"]).is_empty(), "a network was made for a refused deploy");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn a_network_we_did_not_make_is_not_used() {
    if !enabled() {
        return;
    }
    let mut w = World::start("foreign").await;
    let app = w.app("a");
    let g = w.group("g");
    // Someone else's network that happens to have the name the agent would use.
    let made = docker(&["network", "create", &format!("transform-net-{g}")]);
    assert!(!made.contains("Error"), "{made}");
    let mut d = nginx(&app, free_port());
    d.network = g;
    let e = w.refused("f1", d).await;
    assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::AlreadyExists, "{e:?}");
    assert!(e.message.contains("not a bridge network created by this agent"), "{}", e.message);
}

#[tokio::test]
async fn hello_describes_the_host() {
    let mut cp = FakeCp::start(None).await;
    let mut cfg = test_config(cp.addr);
    cfg.private_ip = Some("10.20.30.40".parse().unwrap());
    cfg.labels = [("pool".to_string(), "gpu".to_string()), ("zone".to_string(), "eu-1".to_string())].into();
    let shutdown = CancellationToken::new();
    let state_dir = cfg.state_dir.clone();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    let Some(Out::Hello(h)) = hello.payload else { unreachable!() };
    let host = h.host.expect("Hello carries the host");
    assert!(host.cpus > 0 && host.mem_total > 0, "{host:?}");
    assert_eq!(host.private_ip, "10.20.30.40");
    assert_eq!(host.labels.get("pool").map(String::as_str), Some("gpu"));
    assert_eq!(host.labels.len(), 2);
    shutdown.cancel();
    tokio::time::sleep(Duration::from_millis(50)).await;
    std::fs::remove_dir_all(state_dir).ok();
}
