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
        let _ = std::process::Command::new("docker").args(["rm", "-f", &format!("transform-{}", self.0)]).output();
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
        ports: vec![PortMapping { host_port: host_port as u32, container_port: 80 }],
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
        ports: vec![PortMapping { host_port: host_port as u32, container_port: 80 }],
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
