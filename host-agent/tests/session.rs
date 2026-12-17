mod support;

use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, control_message::Payload as In, *},
    Agent,
};

fn spawn_agent(cp: &FakeCp) -> CancellationToken {
    spawn_agent_with(cp, |_| {})
}

fn spawn_agent_with(cp: &FakeCp, tweak: impl FnOnce(&mut transform_agent::config::Config)) -> CancellationToken {
    let mut cfg = test_config(cp.addr);
    tweak(&mut cfg);
    let agent = Agent::new(cfg).unwrap();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(agent, shutdown.clone()));
    shutdown
}

fn command(id: &str, payload: Option<In>) -> ControlMessage {
    ControlMessage { request_id: id.into(), payload }
}

fn error_code(m: &AgentMessage) -> ErrorCode {
    match &m.payload {
        Some(Out::Error(e)) => ErrorCode::try_from(e.code).unwrap(),
        other => panic!("expected error, got {other:?}"),
    }
}

#[tokio::test]
async fn hello_is_first_message() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    let m = cp.recv_where(5, |_| true).await;
    let Some(Out::Hello(h)) = m.payload else { panic!("first message was not Hello: {m:?}") };
    assert_eq!(h.agent_id, "test-agent");
    assert_eq!(h.agent_version, env!("CARGO_PKG_VERSION"));
    shutdown.cancel();
}

#[tokio::test]
async fn heartbeats_arrive_repeatedly() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    for _ in 0..3 {
        cp.recv_where(5, |p| matches!(p, Out::Heartbeat(_))).await;
    }
    shutdown.cancel();
}

#[tokio::test]
async fn reconnects_after_control_plane_restart() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;

    let addr = cp.stop().await;
    let mut cp = FakeCp::start(Some(addr)).await;
    // Backoff starts at ~1s, so a fresh Hello should land well inside 15s.
    cp.recv_where(15, |p| matches!(p, Out::Hello(_))).await;
    shutdown.cancel();
}

#[tokio::test]
async fn invalid_command_is_accepted_then_rejected() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;

    cp.send(command("r1", Some(In::DeployStaticSite(DeployStaticSite::default())))).await;
    let accepted = cp.recv_where(5, |p| matches!(p, Out::Accepted(_))).await;
    assert_eq!(accepted.request_id, "r1");
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "r1");
    // Every command is implemented now; an empty request fails validation, but
    // still goes through the accepted-then-answered sequence.
    assert_eq!(error_code(&err), ErrorCode::InvalidArgument);
    shutdown.cancel();
}

#[tokio::test]
async fn malformed_commands_get_errors() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;

    cp.send(command("", Some(In::ContainerStatus(ContainerStatus { app: "a".into() })))).await;
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(error_code(&err), ErrorCode::InvalidArgument);

    cp.send(command("r2", None)).await;
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(error_code(&err), ErrorCode::InvalidArgument);

    cp.send(command("r3", Some(In::Cancel(Cancel { target_request_id: "nope".into() })))).await;
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "r3");
    assert_eq!(error_code(&err), ErrorCode::NotFound);
    shutdown.cancel();
}

#[tokio::test]
async fn invalid_container_arguments_are_rejected_before_touching_docker() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;

    let bad_app = DeployContainer { app: "Bad App".into(), image: "busybox".into(), ..Default::default() };
    cp.send(command("v1", Some(In::DeployContainer(bad_app)))).await;
    assert_eq!(error_code(&cp.recv_where(5, |p| matches!(p, Out::Error(_))).await), ErrorCode::InvalidArgument);

    let no_image = DeployContainer { app: "web".into(), ..Default::default() };
    cp.send(command("v2", Some(In::DeployContainer(no_image)))).await;
    assert_eq!(error_code(&cp.recv_where(5, |p| matches!(p, Out::Error(_))).await), ErrorCode::InvalidArgument);

    let bad_port = DeployContainer {
        app: "web".into(),
        image: "busybox".into(),
        ports: vec![PortMapping { host_port: 0, container_port: 80, ..Default::default() }],
        ..Default::default()
    };
    cp.send(command("v3", Some(In::DeployContainer(bad_port)))).await;
    assert_eq!(error_code(&cp.recv_where(5, |p| matches!(p, Out::Error(_))).await), ErrorCode::InvalidArgument);
    shutdown.cancel();
}

#[tokio::test]
async fn metrics_are_pushed_on_an_interval_when_enabled() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent_with(&cp, |c| c.metrics_interval = std::time::Duration::from_millis(300));
    let first = cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;
    assert!(first.request_id.is_empty());

    let mut reports = Vec::new();
    for _ in 0..2 {
        let m = cp.recv_where(10, |p| matches!(p, Out::Metrics(_))).await;
        assert!(m.request_id.is_empty(), "metrics are unsolicited");
        let Some(Out::Metrics(metrics)) = m.payload else { unreachable!() };
        reports.push(metrics);
    }
    for r in &reports {
        let host = r.host.as_ref().expect("host metrics present");
        assert!(host.mem_total > 0 && host.mem_used <= host.mem_total, "{host:?}");
        assert!(host.cpu_pct >= 0.0 && host.cpu_pct <= 100.0 * 1024.0, "{host:?}");
        assert!(host.disk_total > 0 && host.disk_used <= host.disk_total, "{host:?}");
        assert!(host.load1 >= 0.0);
    }
    shutdown.cancel();
}

#[tokio::test]
async fn metrics_are_off_by_default_in_tests_and_when_set_to_zero() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp); // test_config uses a zero interval
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;
    let seen = cp.drain(700).await;
    assert!(seen.iter().any(|m| matches!(m.payload, Some(Out::Heartbeat(_)))), "agent should still be alive: {seen:?}");
    assert!(!seen.iter().any(|m| matches!(m.payload, Some(Out::Metrics(_)))), "metrics must be disabled: {seen:?}");
    shutdown.cancel();
}

#[tokio::test]
async fn metrics_do_not_get_in_the_way_of_commands() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent_with(&cp, |c| c.metrics_interval = std::time::Duration::from_millis(100));
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;
    cp.send(command("v1", Some(In::ContainerStatus(ContainerStatus { app: "Bad App".into() })))).await;
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "v1");
    assert_eq!(error_code(&err), ErrorCode::InvalidArgument);
    shutdown.cancel();
}
