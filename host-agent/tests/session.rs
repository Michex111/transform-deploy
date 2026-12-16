mod support;

use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, control_message::Payload as In, *},
    Agent,
};

fn spawn_agent(cp: &FakeCp) -> CancellationToken {
    let agent = Agent::new(test_config(cp.addr)).unwrap();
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
        ports: vec![PortMapping { host_port: 0, container_port: 80 }],
        ..Default::default()
    };
    cp.send(command("v3", Some(In::DeployContainer(bad_port)))).await;
    assert_eq!(error_code(&cp.recv_where(5, |p| matches!(p, Out::Error(_))).await), ErrorCode::InvalidArgument);
    shutdown.cancel();
}
