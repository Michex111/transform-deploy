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
async fn unimplemented_command_is_accepted_then_rejected() {
    let mut cp = FakeCp::start(None).await;
    let shutdown = spawn_agent(&cp);
    cp.recv_where(5, |p| matches!(p, Out::Hello(_))).await;

    cp.send(command("r1", Some(In::StopContainer(StopContainer { app: "a".into(), remove: false })))).await;
    let accepted = cp.recv_where(5, |p| matches!(p, Out::Accepted(_))).await;
    assert_eq!(accepted.request_id, "r1");
    let err = cp.recv_where(5, |p| matches!(p, Out::Error(_))).await;
    assert_eq!(err.request_id, "r1");
    assert_eq!(error_code(&err), ErrorCode::Unimplemented);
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
