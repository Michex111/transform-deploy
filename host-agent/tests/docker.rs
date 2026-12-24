//! End-to-end against the real Docker daemon. Opt in with:
//!   DOCKER_TESTS=1 cargo test --test docker -- --ignored
//! Only touches containers named transform-agent-it-*.

mod support;

use std::time::Duration;
use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, command_result::Detail, control_message::Payload as In, *},
    Agent,
};

/// Removes the test container even when an assertion fails.
struct Cleanup(String);
impl Drop for Cleanup {
    fn drop(&mut self) {
        for name in [format!("transform-{}", self.0), format!("transform-{}-PREV", self.0)] {
            let _ = std::process::Command::new("docker").args(["rm", "-f", &name]).output();
        }
    }
}

fn enabled() -> bool {
    std::env::var("DOCKER_TESTS").is_ok_and(|v| v == "1")
}

fn free_port() -> u16 {
    std::net::TcpListener::bind("127.0.0.1:0").unwrap().local_addr().unwrap().port()
}

fn cmd(id: &str, p: In) -> ControlMessage {
    ControlMessage { request_id: id.into(), payload: Some(p) }
}

/// Send a command and return its final reply (result or error).
async fn run(cp: &mut FakeCp, id: &str, p: In) -> AgentMessage {
    cp.send(cmd(id, p)).await;
    let id = id.to_string();
    cp.recv_where(120, move |o| matches!(o, Out::Result(_) | Out::Error(_))).await.tap(|m| assert_eq!(m.request_id, id))
}

trait Tap: Sized {
    fn tap(self, f: impl FnOnce(&Self)) -> Self {
        f(&self);
        self
    }
}
impl Tap for AgentMessage {}

fn status_of(m: &AgentMessage) -> StatusResult {
    match &m.payload {
        Some(Out::Result(CommandResult { detail: Some(Detail::Status(s)), .. })) => s.clone(),
        other => panic!("expected status result, got {other:?}"),
    }
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn deploy_status_reconnect_stop() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let app = format!("agent-it-{}", std::process::id());
    let _cleanup = Cleanup(app.clone());
    let mut cp = FakeCp::start(None).await;
    let cfg = test_config(cp.addr);
    let state_dir = cfg.state_dir.clone();
    let agent = Agent::new(cfg).unwrap();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(agent.clone(), shutdown.clone()));
    cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;

    // Deploy nginx on a free host port.
    let host_port = free_port();
    let deploy = DeployContainer {
        app: app.clone(),
        image: "nginx:alpine".into(),
        env: [("PUBLIC".to_string(), "1".to_string()), ("SECRET".to_string(), "s3cr3t-value".to_string())].into(),
        secret_keys: vec!["SECRET".into()],
        ports: vec![PortMapping { host_port: host_port as u32, container_port: 80, ..Default::default() }],
        ..Default::default()
    };
    let reply = run(&mut cp, "d1", In::DeployContainer(deploy)).await;
    let Some(Out::Result(CommandResult { detail: Some(Detail::Deploy(d)), .. })) = reply.payload else {
        panic!("deploy failed: {reply:?}");
    };
    assert!(!d.container_id.is_empty());

    // Running, and reachable on the mapped port.
    let st = status_of(&run(&mut cp, "s1", In::ContainerStatus(ContainerStatus { app: app.clone() })).await);
    assert!(st.exists);
    assert_eq!(st.state, "running");
    tokio::time::sleep(Duration::from_secs(1)).await;
    assert!(tokio::net::TcpStream::connect(("127.0.0.1", host_port)).await.is_ok());

    // State file has the app but not the secret value.
    let saved = std::fs::read_to_string(state_dir.join("state.json")).unwrap();
    assert!(saved.contains(&app) && saved.contains("PUBLIC"));
    assert!(!saved.contains("s3cr3t-value"));

    // Redeploy replaces the container.
    let again = DeployContainer {
        app: app.clone(),
        image: "nginx:alpine".into(),
        ports: vec![PortMapping { host_port: host_port as u32, container_port: 80, ..Default::default() }],
        ..Default::default()
    };
    let reply = run(&mut cp, "d2", In::DeployContainer(again)).await;
    let Some(Out::Result(CommandResult { detail: Some(Detail::Deploy(d2)), .. })) = reply.payload else {
        panic!("redeploy failed: {reply:?}");
    };
    assert_ne!(d.container_id, d2.container_id);

    // A reconnecting agent reports the running app in Hello.
    let addr = cp.stop().await;
    let mut cp = FakeCp::start(Some(addr)).await;
    let hello = cp.recv_where(20, |p| matches!(p, Out::Hello(_))).await;
    let Some(Out::Hello(h)) = hello.payload else { unreachable!() };
    assert!(h.apps.iter().any(|a| a.app == app && a.state == "running"), "apps: {:?}", h.apps);

    // Stop + remove; status then reports it gone, and a second stop is NOT_FOUND.
    let stop = StopContainer { app: app.clone(), remove: true };
    let reply = run(&mut cp, "x1", In::StopContainer(stop.clone())).await;
    assert!(matches!(reply.payload, Some(Out::Result(_))), "{reply:?}");
    assert!(!status_of(&run(&mut cp, "s2", In::ContainerStatus(ContainerStatus { app: app.clone() })).await).exists);
    let reply = run(&mut cp, "x2", In::StopContainer(stop)).await;
    match reply.payload {
        Some(Out::Error(e)) => assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::NotFound),
        other => panic!("expected NOT_FOUND, got {other:?}"),
    }
    shutdown.cancel();
    std::fs::remove_dir_all(state_dir).ok();
}

/// A container named like ours but without our label must never be touched.
#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn unmanaged_container_with_our_name_is_left_alone() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let app = format!("agent-it-foreign-{}", std::process::id());
    let _cleanup = Cleanup(app.clone());
    let made = std::process::Command::new("docker")
        .args(["run", "-d", "--name", &format!("transform-{app}"), "busybox", "sleep", "120"])
        .output()
        .unwrap();
    assert!(made.status.success(), "{}", String::from_utf8_lossy(&made.stderr));

    let mut cp = FakeCp::start(None).await;
    let cfg = test_config(cp.addr);
    let state_dir = cfg.state_dir.clone();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;

    let deploy = DeployContainer { app: app.clone(), image: "busybox".into(), ..Default::default() };
    let replies = [
        run(&mut cp, "f1", In::DeployContainer(deploy)).await,
        run(&mut cp, "f2", In::StopContainer(StopContainer { app: app.clone(), remove: true })).await,
        run(&mut cp, "f3", In::ContainerStatus(ContainerStatus { app: app.clone() })).await,
    ];
    for r in replies {
        match r.payload {
            Some(Out::Error(e)) => assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::AlreadyExists),
            other => panic!("expected ALREADY_EXISTS, got {other:?}"),
        }
    }
    let out = std::process::Command::new("docker")
        .args(["inspect", "-f", "{{.State.Running}}", &format!("transform-{app}")])
        .output()
        .unwrap();
    assert_eq!(String::from_utf8_lossy(&out.stdout).trim(), "true", "foreign container was disturbed");
    shutdown.cancel();
    std::fs::remove_dir_all(state_dir).ok();
}

// ---------------------------------------------------------------- Phase 3

struct Env {
    cp: FakeCp,
    app: String,
    state_dir: std::path::PathBuf,
    shutdown: CancellationToken,
    _cleanup: Cleanup,
}

impl Env {
    async fn start(tag: &str) -> Self {
        Self::start_with(tag, |_| {}).await
    }

    async fn start_with(tag: &str, tweak: impl FnOnce(&mut transform_agent::config::Config)) -> Self {
        let app = format!("agent-it-{tag}-{}", std::process::id());
        let _cleanup = Cleanup(app.clone());
        let mut cp = FakeCp::start(None).await;
        let mut cfg = test_config(cp.addr);
        tweak(&mut cfg);
        let state_dir = cfg.state_dir.clone();
        let shutdown = CancellationToken::new();
        tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
        cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
        Self { cp, app, state_dir, shutdown, _cleanup }
    }

    fn deploy(&self, image: &str, host_port: u16, health: Option<HealthCheck>) -> In {
        In::DeployContainer(DeployContainer {
            app: self.app.clone(),
            image: image.into(),
            env: [("SECRET".to_string(), "s3cr3t-value".to_string())].into(),
            secret_keys: vec!["SECRET".into()],
            ports: vec![PortMapping { host_port: host_port as u32, container_port: 80, ..Default::default() }],
            health,
            ..Default::default()
        })
    }

    async fn deployed(&mut self, id: &str, p: In) -> DeployResult {
        let reply = run(&mut self.cp, id, p).await;
        match reply.payload {
            Some(Out::Result(CommandResult { detail: Some(Detail::Deploy(d)), .. })) => d,
            other => panic!("deploy {id} failed: {other:?}"),
        }
    }

    async fn failed(&mut self, id: &str, p: In) -> CommandError {
        match run(&mut self.cp, id, p).await.payload {
            Some(Out::Error(e)) => e,
            other => panic!("deploy {id} should have failed: {other:?}"),
        }
    }

    async fn status(&mut self, id: &str) -> StatusResult {
        let app = self.app.clone();
        status_of(&run(&mut self.cp, id, In::ContainerStatus(ContainerStatus { app })).await)
    }

    fn state(&self) -> String {
        std::fs::read_to_string(self.state_dir.join("state.json")).unwrap_or_default()
    }
}

impl Drop for Env {
    fn drop(&mut self) {
        self.shutdown.cancel();
        std::fs::remove_dir_all(&self.state_dir).ok();
    }
}

fn http_check(path: &str, timeout: u32) -> HealthCheck {
    HealthCheck {
        check: Some(health_check::Check::Http(HttpCheck { port: 0, path: path.into(), expect_status: 200 })),
        timeout_secs: timeout,
        interval_secs: 1,
    }
}

fn container_exists(name: &str) -> bool {
    std::process::Command::new("docker").args(["inspect", name]).output().unwrap().status.success()
}

fn code(e: &CommandError) -> ErrorCode {
    ErrorCode::try_from(e.code).unwrap()
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn failed_health_check_restores_previous_container() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("rollback").await;
    let port = free_port();
    let v1 = env.deployed("d1", env.deploy("nginx:alpine", port, Some(http_check("/", 20)))).await;

    let err = env.failed("d2", env.deploy("nginx:alpine", port, Some(http_check("/nope", 5)))).await;
    assert_eq!(code(&err), ErrorCode::HealthCheckFailed, "{err:?}");
    assert!(err.message.contains("rolled back"), "{}", err.message);
    assert!(err.detail.contains("/nope"), "expected nginx access log in detail, got: {:?}", err.detail);
    assert!(!err.detail.contains("s3cr3t-value"));

    // The very same container is back, running, and serving on the port.
    let st = env.status("s1").await;
    assert!(st.exists);
    assert_eq!(st.state, "running");
    assert_eq!(st.container_id, v1.container_id);
    assert!(!container_exists(&format!("transform-{}-PREV", env.app)));
    tokio::time::sleep(Duration::from_secs(1)).await;
    assert!(tokio::net::TcpStream::connect(("127.0.0.1", port)).await.is_ok());
    // State still describes the last good deploy.
    // Compare the exact field: bare "d2" can occur inside a hex container id.
    assert!(env.state().contains(r#""deploy_id": "d1""#) && !env.state().contains(r#""deploy_id": "d2""#), "{}", env.state());
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn healthy_deploy_replaces_and_cleans_up() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("swap").await;
    let port = free_port();
    let v1 = env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;
    let v2 = env.deployed("d2", env.deploy("nginx:alpine", port, Some(http_check("/", 20)))).await;
    assert_ne!(v1.container_id, v2.container_id);
    assert!(!container_exists(&format!("transform-{}-PREV", env.app)));
    assert_eq!(env.status("s1").await.container_id, v2.container_id);
    assert!(env.state().contains(r#""deploy_id": "d2""#));
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn failed_first_deploy_leaves_nothing_behind() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("first").await;
    let port = free_port();

    // busybox's default command exits at once (and the restart policy makes it
    // flap): caught without waiting out the budget.
    let started = std::time::Instant::now();
    let err = env.failed("d1", env.deploy("busybox", port, Some(http_check("/", 30)))).await;
    assert_eq!(code(&err), ErrorCode::HealthCheckFailed);
    assert!(
        (err.message.contains("exited") || err.message.contains("restarting")) && err.message.contains("no previous container"),
        "{}",
        err.message
    );
    assert!(started.elapsed() < Duration::from_secs(20));
    assert!(!env.status("s1").await.exists);
    assert!(!env.state().contains(&env.app));

    // An image with no HEALTHCHECK can't satisfy a docker health probe.
    let docker_health = HealthCheck { check: Some(health_check::Check::Docker(DockerHealthCheck {})), timeout_secs: 10, interval_secs: 1 };
    let err = env.failed("d2", env.deploy("nginx:alpine", port, Some(docker_health))).await;
    assert!(err.message.contains("no HEALTHCHECK"), "{}", err.message);
    assert!(!env.status("s2").await.exists);
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn cancel_during_health_check_rolls_back() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("cancel").await;
    let port = free_port();
    let v1 = env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;

    env.cp.send(cmd("d2", env.deploy("nginx:alpine", port, Some(http_check("/nope", 60))))).await;
    env.cp.recv_where(60, |p| matches!(p, Out::Progress(pr) if pr.phase == "health_check")).await;
    env.cp.send(cmd("c1", In::Cancel(Cancel { target_request_id: "d2".into() }))).await;

    let ack = env.cp.recv_where(30, |p| matches!(p, Out::Result(_))).await;
    assert_eq!(ack.request_id, "c1");
    let err = env.cp.recv_where(60, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "d2");
    let Some(Out::Error(e)) = err.payload else { unreachable!() };
    assert_eq!(code(&e), ErrorCode::Cancelled);

    let st = env.status("s1").await;
    assert_eq!((st.exists, st.state.as_str(), st.container_id.as_str()), (true, "running", v1.container_id.as_str()));
    assert!(!container_exists(&format!("transform-{}-PREV", env.app)));
}

// ---------------------------------------------------------------- Phase 4

const SECRET: &str = "s3cr3t-value";

/// nginx logs the request path, which is how we get a secret into the logs.
async fn hit(port: u16, path: &str) {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let mut s = tokio::net::TcpStream::connect(("127.0.0.1", port)).await.unwrap();
    s.write_all(format!("GET {path} HTTP/1.0\r\n\r\n").as_bytes()).await.unwrap();
    let mut sink = Vec::new();
    s.read_to_end(&mut sink).await.ok();
}

/// Collects LogChunk data for `request_id` until `until` returns true or time runs out.
async fn collect_logs(cp: &mut FakeCp, request_id: &str, secs: u64, until: impl Fn(&str) -> bool) -> String {
    let mut text = String::new();
    let deadline = tokio::time::Instant::now() + Duration::from_secs(secs);
    while tokio::time::Instant::now() < deadline && !until(&text) {
        let left = deadline.saturating_duration_since(tokio::time::Instant::now()).as_secs().max(1);
        let m = cp.recv_where(left, |p| matches!(p, Out::LogChunk(_) | Out::Result(_) | Out::Error(_))).await;
        match m.payload {
            Some(Out::LogChunk(c)) => {
                assert_eq!(m.request_id, request_id);
                text.push_str(&String::from_utf8_lossy(&c.data));
            }
            _ => break, // the stream ended
        }
    }
    text
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn streamed_logs_have_secrets_masked() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("logs").await;
    let port = free_port();
    env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;
    hit(port, &format!("/{SECRET}")).await;
    hit(port, "/visible-path").await;

    // Snapshot: everything so far, then the stream ends by itself.
    let app = env.app.clone();
    env.cp.send(cmd("l1", In::StreamLogs(StreamLogs { app, follow: false, tail: 0, since_unix: 0 }))).await;
    let text = collect_logs(&mut env.cp, "l1", 20, |_| false).await;
    assert!(text.contains("GET /****"), "secret not masked in: {text}");
    assert!(text.contains("/visible-path"), "ordinary lines missing: {text}");
    assert!(!text.contains(SECRET), "secret leaked: {text}");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn follow_streams_live_and_cancel_ends_it() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("follow").await;
    let port = free_port();
    env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;

    let app = env.app.clone();
    env.cp.send(cmd("l1", In::StreamLogs(StreamLogs { app, follow: true, tail: 1, since_unix: 0 }))).await;
    env.cp.recv_where(10, |p| matches!(p, Out::Accepted(_))).await;
    tokio::time::sleep(Duration::from_millis(500)).await;

    hit(port, &format!("/live-{SECRET}")).await;
    let text = collect_logs(&mut env.cp, "l1", 10, |t| t.contains("/live-")).await;
    assert!(text.contains("/live-****"), "live line missing or unmasked: {text}");
    assert!(!text.contains(SECRET));

    env.cp.send(cmd("c1", In::Cancel(Cancel { target_request_id: "l1".into() }))).await;
    let err = env.cp.recv_where(10, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "l1");
    let Some(Out::Error(e)) = err.payload else { unreachable!() };
    assert_eq!(code(&e), ErrorCode::Cancelled);
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn masking_survives_an_agent_restart() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("restart").await;
    let port = free_port();
    env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;
    hit(port, &format!("/{SECRET}")).await;

    // A brand-new agent process: no secrets in memory, only the state file and the container.
    env.shutdown.cancel();
    let mut cp = FakeCp::start(None).await;
    let mut cfg = test_config(cp.addr);
    cfg.state_dir = env.state_dir.clone();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;

    let app = env.app.clone();
    cp.send(cmd("l1", In::StreamLogs(StreamLogs { app, follow: false, tail: 0, since_unix: 0 }))).await;
    let text = collect_logs(&mut cp, "l1", 20, |_| false).await;
    shutdown.cancel();
    assert!(text.contains("GET /****"), "secret not masked after restart: {text}");
    assert!(!text.contains(SECRET), "secret leaked after restart: {text}");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn logs_for_unknown_app_is_not_found() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("nologs").await;
    let app = env.app.clone();
    let reply = run(&mut env.cp, "l1", In::StreamLogs(StreamLogs { app, ..Default::default() })).await;
    match reply.payload {
        Some(Out::Error(e)) => assert_eq!(code(&e), ErrorCode::NotFound),
        other => panic!("expected NOT_FOUND, got {other:?}"),
    }
}

// ---------------------------------------------------------------- Phase 6

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn metrics_report_the_deployed_container_and_only_ours() {
    if !enabled() {
        return;
    }
    let mut env = Env::start_with("metrics", |c| c.metrics_interval = Duration::from_millis(500)).await;
    let port = free_port();
    env.deployed("d1", env.deploy("nginx:alpine", port, None)).await;
    hit(port, "/warm-up").await;

    let app = env.app.clone();
    let m = env
        .cp
        .recv_where(60, move |p| matches!(p, Out::Metrics(m) if m.containers.iter().any(|c| c.app == app && c.mem_bytes > 0)))
        .await;
    let Some(Out::Metrics(metrics)) = m.payload else { unreachable!() };
    let ours = metrics.containers.iter().find(|c| c.app == env.app).unwrap();
    assert!(ours.cpu_pct >= 0.0 && ours.cpu_pct.is_finite(), "{ours:?}");
    assert_eq!(ours.restarts, 0);
    assert!(ours.mem_limit > 0, "the memory limit should be reported: {ours:?}");
    assert!(ours.net_rx > 0, "the warm-up request should show up as received bytes: {ours:?}");
    // The host runs other containers; only ones carrying our label may be reported.
    assert!(
        metrics.containers.iter().all(|c| c.app.starts_with("agent-it-")),
        "foreign containers leaked into metrics: {:?}",
        metrics.containers.iter().map(|c| &c.app).collect::<Vec<_>>()
    );
}

#[tokio::test]
#[ignore = "needs Docker: DOCKER_TESTS=1 cargo test --test docker -- --ignored"]
async fn a_start_command_replaces_the_images_and_the_agent_says_it_can() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let app = format!("agent-it-command-{}", std::process::id());
    let _cleanup = Cleanup(app.clone());
    let mut cp = FakeCp::start(None).await;
    let cfg = test_config(cp.addr);
    let state_dir = cfg.state_dir.clone();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    match hello.payload {
        Some(Out::Hello(h)) => assert!(h.capabilities.iter().any(|c| c == "command"), "{:?}", h.capabilities),
        other => panic!("{other:?}"),
    }

    let cmd_of = |name: &str| {
        let out = std::process::Command::new("docker")
            .args(["inspect", "-f", "{{json .Config.Cmd}}", &format!("transform-{name}")])
            .output()
            .unwrap();
        String::from_utf8_lossy(&out.stdout).trim().to_string()
    };

    // busybox's own command is `sh`, which exits at once without a terminal; the replacement keeps it up.
    let with = DeployContainer {
        app: app.clone(),
        image: "busybox".into(),
        command: vec!["sleep".into(), "300".into()],
        ..Default::default()
    };
    let reply = run(&mut cp, "c1", In::DeployContainer(with)).await;
    assert!(matches!(reply.payload, Some(Out::Result(_))), "{reply:?}");
    assert_eq!(cmd_of(&app), r#"["sleep","300"]"#);

    // A request the agent refuses leaves the running container alone.
    let bad = DeployContainer { app: app.clone(), image: "busybox".into(), command: vec![String::new()], ..Default::default() };
    let reply = run(&mut cp, "c2", In::DeployContainer(bad)).await;
    match reply.payload {
        Some(Out::Error(e)) => assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::InvalidArgument),
        other => panic!("an empty program should be refused: {other:?}"),
    }
    assert_eq!(cmd_of(&app), r#"["sleep","300"]"#, "a refused request must leave the running container alone");
    shutdown.cancel();
    std::fs::remove_dir_all(state_dir).ok();
}

// ---------------------------------------------------------------- container events

fn container_event(m: &AgentMessage) -> ContainerEvent {
    match &m.payload {
        Some(Out::ContainerEvent(e)) => e.clone(),
        other => panic!("expected a container event, got {other:?}"),
    }
}

/// The next event about `app`. Every agent watches the whole host, so tests that run alongside see each other's
/// containers: those events are skipped.
async fn next_event(cp: &mut FakeCp, app: &str, secs: u64) -> ContainerEvent {
    loop {
        let ev = container_event(&cp.recv_where(secs, |p| matches!(p, Out::ContainerEvent(_))).await);
        if ev.app == app {
            return ev;
        }
    }
}

/// A container that stays up past the default "still running after 5s" check, then does `after`.
fn then(app: &str, mem: u64, after: &str) -> In {
    In::DeployContainer(DeployContainer {
        app: app.into(),
        image: "busybox".into(),
        // Past the five seconds a deploy watches it, with room for a busy machine: it fails after it was deployed.
        command: vec!["sh".into(), "-c".into(), format!("sleep 10; {after}")],
        resources: (mem > 0).then(|| Resources { memory_bytes: mem, ..Default::default() }),
        ..Default::default()
    })
}

#[tokio::test]
#[ignore = "needs Docker: DOCKER_TESTS=1 cargo test --test docker -- --ignored"]
async fn a_crash_and_its_restart_are_reported_and_a_stop_we_asked_for_is_not() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let mut env = Env::start("events-crash").await;
    let app = env.app.clone();
    env.deployed("d1", then(&app, 0, "exit 3")).await;

    let crashed = next_event(&mut env.cp, &app, 30).await;
    assert_eq!((crashed.app.as_str(), crashed.kind, crashed.exit_code), (app.as_str(), container_event::Kind::Crashed as i32, 3), "{crashed:?}");
    assert!(!crashed.container_id.is_empty());
    let restarted = next_event(&mut env.cp, &app, 30).await;
    assert_eq!((restarted.app.as_str(), restarted.kind), (app.as_str(), container_event::Kind::Restarted as i32), "{restarted:?}");

    // Stopping and removing it ourselves says nothing, however it ends.
    let stop = run(&mut env.cp, "s1", In::StopContainer(StopContainer { app: app.clone(), remove: true })).await;
    assert!(matches!(stop.payload, Some(Out::Result(_))), "{stop:?}");
    let after = env.cp.drain(3000).await;
    assert!(
        !after.iter().any(|m| matches!(m.payload, Some(Out::ContainerEvent(_)))),
        "our own stop was reported: {after:?}"
    );
}

#[tokio::test]
#[ignore = "needs Docker: DOCKER_TESTS=1 cargo test --test docker -- --ignored"]
async fn running_out_of_memory_is_one_oom_report_and_the_agent_advertises_the_capability() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let app = format!("agent-it-oom-{}", std::process::id());
    let _cleanup = Cleanup(app.clone());
    let mut cp = FakeCp::start(None).await;
    let cfg = test_config(cp.addr);
    let state_dir = cfg.state_dir.clone();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    match hello.payload {
        Some(Out::Hello(h)) => assert!(h.capabilities.iter().any(|c| c == "container_events"), "{:?}", h.capabilities),
        other => panic!("{other:?}"),
    }
    // 16 MiB limit; the shell holds a 60 MB string.
    let reply = run(&mut cp, "o1", then(&app, 16 << 20, "x=$(head -c 60000000 /dev/zero | tr '\\0' a); sleep 1")).await;
    assert!(matches!(reply.payload, Some(Out::Result(_))), "{reply:?}");

    let oom = next_event(&mut cp, &app, 30).await;
    assert_eq!((oom.app.as_str(), oom.kind), (app.as_str(), container_event::Kind::Oom as i32), "{oom:?}");
    // The exit that follows the kill is the same story, not a crash on top of it.
    let rest = cp.drain(1500).await;
    assert!(
        !rest.iter().any(|m| matches!(&m.payload, Some(Out::ContainerEvent(e)) if e.kind == container_event::Kind::Crashed as i32)),
        "an out-of-memory kill was also reported as a crash: {rest:?}"
    );
    shutdown.cancel();
    std::fs::remove_dir_all(state_dir).ok();
}

// ---------------------------------------------------------------- shipped logs

fn batch_lines(m: &AgentMessage) -> Vec<LogRecord> {
    match &m.payload {
        Some(Out::LogBatch(b)) => b.records.clone(),
        other => panic!("expected a log batch, got {other:?}"),
    }
}

/// Collects shipped lines until `want` have arrived (or time runs out).
async fn collect_lines(cp: &mut FakeCp, want: usize, secs: u64) -> Vec<LogRecord> {
    let mut out = Vec::new();
    let deadline = std::time::Instant::now() + Duration::from_secs(secs);
    while out.len() < want && std::time::Instant::now() < deadline {
        let m = cp.recv_where(secs, |p| matches!(p, Out::LogBatch(_))).await;
        out.extend(batch_lines(&m));
    }
    out
}

#[tokio::test]
#[ignore = "needs Docker: DOCKER_TESTS=1 cargo test --test docker -- --ignored"]
async fn shipped_logs_are_masked_and_resume_after_an_agent_restart_without_a_gap_or_a_repeat() {
    if !enabled() {
        eprintln!("skipped: DOCKER_TESTS != 1");
        return;
    }
    let app = format!("agent-it-logs-{}", std::process::id());
    let _cleanup = Cleanup(app.clone());
    let mut cp = FakeCp::start(None).await;
    let mut cfg = test_config(cp.addr);
    cfg.log_lines_per_sec = 500;
    let state_dir = cfg.state_dir.clone();
    let first = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), first.clone()));
    let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    match hello.payload {
        Some(Out::Hello(h)) => assert!(h.capabilities.iter().any(|c| c == "log_ship"), "{:?}", h.capabilities),
        other => panic!("{other:?}"),
    }

    // Numbers its lines, one every 200 ms, and prints a secret (and a long line) with each.
    let deploy = DeployContainer {
        app: app.clone(),
        image: "busybox".into(),
        env: [("SEC".to_string(), "hunter2hunter2".to_string())].into(),
        secret_keys: vec!["SEC".into()],
        command: vec![
            "sh".into(),
            "-c".into(),
            "sleep 6; i=0; while true; do i=$((i+1)); echo \"n$i token=$SEC\"; if [ $((i % 5)) = 0 ]; then echo \"n$i.err on stderr\" >&2; fi; sleep 0.2; done".into(),
        ],
        ..Default::default()
    };
    let reply = run(&mut cp, "l1", In::DeployContainer(deploy)).await;
    assert!(matches!(reply.payload, Some(Out::Result(_))), "{reply:?}");

    let before = collect_lines(&mut cp, 8, 30).await;
    assert!(before.len() >= 8, "only {} lines shipped", before.len());
    let leaked: Vec<_> = before.iter().filter(|l| l.line.contains("hunter2")).collect();
    assert!(leaked.is_empty(), "a secret was shipped: {leaked:?}");
    assert!(before.iter().any(|l| l.line.contains("token=****")), "{before:?}");
    assert!(
        before.iter().any(|l| l.line.ends_with("on stderr") && l.stream == log_chunk::Stream::Stderr as i32),
        "stderr lines should say so: {before:?}"
    );
    assert!(before.iter().all(|l| l.ts_unix_nanos > 1_600_000_000_000_000_000), "{before:?}");

    // The agent goes away for a few seconds while the container keeps writing.
    first.cancel();
    tokio::time::sleep(Duration::from_secs(4)).await;
    let _ = cp.drain(0).await;
    let mut cfg2 = test_config(cp.addr);
    cfg2.log_lines_per_sec = 500;
    cfg2.state_dir = state_dir.clone();
    let second = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg2).unwrap(), second.clone()));
    cp.recv_where(15, |p| matches!(p, Out::Hello(_))).await;
    let after = collect_lines(&mut cp, 25, 40).await;
    second.cancel();

    // One unbroken run of numbers across the restart: nothing repeated, nothing missing.
    // Lines of stderr share a number with a stdout line (n5 and n5.err): look at stdout alone.
    let stdout: Vec<u32> = before
        .iter()
        .chain(after.iter())
        .filter(|l| l.stream == log_chunk::Stream::Stdout as i32)
        .filter_map(|l| l.line.strip_prefix('n')?.split(' ').next()?.parse().ok())
        .collect();
    assert!(stdout.len() >= 20, "{stdout:?}");
    for pair in stdout.windows(2) {
        assert_eq!(pair[1], pair[0] + 1, "a gap or a repeat across the restart: {stdout:?}");
    }
    assert!(after.iter().all(|l| !l.line.contains("hunter2")), "a secret was shipped after the restart");
    std::fs::remove_dir_all(state_dir).ok();
}

// ---------------------------------------------------------------- sleep and wake

fn container_state(name: &str) -> String {
    let out = std::process::Command::new("docker").args(["inspect", "-f", "{{.State.Status}}", name]).output().unwrap();
    String::from_utf8_lossy(&out.stdout).trim().to_string()
}

/// A sleeping service is frozen, not stopped: it keeps its port and memory, and waking it resumes the same process.
#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn a_service_sleeps_frozen_and_wakes_where_it_was() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("sleep").await;
    let port = free_port();
    // AGENT_IT_NGINX points at a mirror where Docker Hub's pull limit is in the way.
    let image = std::env::var("AGENT_IT_NGINX").unwrap_or_else(|_| "nginx:alpine".into());
    let d = env.deployed("d1", env.deploy(&image, port, Some(http_check("/", 20)))).await;
    let name = format!("transform-{}", env.app);
    let app = env.app.clone();

    let slept = run(&mut env.cp, "s1", In::SleepContainer(SleepContainer { app: app.clone() })).await;
    assert!(matches!(slept.payload, Some(Out::Result(_))), "{slept:?}");
    assert_eq!(container_state(&name), "paused");
    // Asleep again is fine.
    assert!(matches!(run(&mut env.cp, "s2", In::SleepContainer(SleepContainer { app: app.clone() })).await.payload, Some(Out::Result(_))));
    assert_eq!(env.status("st1").await.state, "paused");

    let woke = run(&mut env.cp, "w1", In::WakeContainer(WakeContainer { app: app.clone() })).await;
    match woke.payload {
        Some(Out::Result(CommandResult { detail: Some(Detail::Wake(w)), .. })) => assert!(w.wake_ms >= 1, "{w:?}"),
        other => panic!("{other:?}"),
    }
    assert_eq!(container_state(&name), "running");
    let st = env.status("st2").await;
    assert_eq!(st.container_id, d.container_id, "waking must resume the same container, not start a new one");
    let body = reqwest::get(format!("http://127.0.0.1:{port}/")).await.unwrap();
    assert!(body.status().is_success());
    // Waking what is awake says so.
    match run(&mut env.cp, "w2", In::WakeContainer(WakeContainer { app: app.clone() })).await.payload {
        Some(Out::Result(CommandResult { detail: Some(Detail::Wake(w)), summary })) => assert_eq!((w.wake_ms, summary.as_str()), (0, "was not asleep")),
        other => panic!("{other:?}"),
    }
    // What is not ours, or not there, is refused.
    let missing = run(&mut env.cp, "w3", In::WakeContainer(WakeContainer { app: "agent-it-nobody".into() })).await;
    assert!(matches!(missing.payload, Some(Out::Error(ref e)) if code(e) == ErrorCode::NotFound), "{missing:?}");
    // Only sandboxes are snapshotted (tests/sandbox.rs): a service is refused, and says why.
    let snap = run(&mut env.cp, "x1", In::SnapshotContainer(SnapshotContainer { app, image: "reg.example/o/s:t".into(), ..Default::default() })).await;
    assert!(matches!(snap.payload, Some(Out::Error(ref e)) if code(e) == ErrorCode::InvalidArgument && e.message.contains("not a sandbox")), "{snap:?}");
}

#[tokio::test]
#[ignore = "needs Docker and network; set DOCKER_TESTS=1"]
async fn a_tcp_check_is_not_fooled_by_the_port_proxy_of_a_crashing_container() {
    if !enabled() {
        return;
    }
    let mut env = Env::start("tcpcrash").await;
    let port = free_port();
    // Exits at once, and the restart policy brings it back again and again: Docker's port proxy still accepts on the
    // published port. The deploy must fail, not report a healthy service.
    let tcp = HealthCheck { check: Some(health_check::Check::Tcp(TcpCheck { port: 0 })), timeout_secs: 15, interval_secs: 1 };
    let mut d = env.deploy("busybox", port, Some(tcp));
    if let In::DeployContainer(ref mut dc) = d {
        dc.command = vec!["sh".into(), "-c".into(), "echo boom >&2; exit 3".into()];
    }
    let err = env.failed("d1", d).await;
    assert_eq!(code(&err), ErrorCode::HealthCheckFailed, "{}", err.message);
    assert!(!env.status("s1").await.exists);
}
