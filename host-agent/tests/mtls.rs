//! Real mutual TLS between the agent and a control plane, with certificates
//! from scripts/gen-dev-certs.sh. Skipped when openssl is not installed.

mod support;

use support::{mtls_config, test_config, Certs, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    config::Config,
    conn,
    pb::{agent_message::Payload as Out, AgentMessage},
    Agent,
};

fn run_agent(cfg: Config) -> CancellationToken {
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    shutdown
}

fn got_hello(seen: &[AgentMessage]) -> bool {
    seen.iter().any(|m| matches!(m.payload, Some(Out::Hello(_))))
}

macro_rules! certs_or_skip {
    ($tag:expr) => {
        match Certs::generate($tag) {
            Some(c) => c,
            None => {
                eprintln!("skipped: openssl not available");
                return;
            }
        }
    };
}

#[tokio::test]
async fn agent_with_a_matching_certificate_connects() {
    let pki = certs_or_skip!("ok");
    let mut cp = FakeCp::start_mtls(None, &pki).await;
    let shutdown = run_agent(mtls_config(cp.addr, &pki, &pki));
    let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    let Some(Out::Hello(h)) = hello.payload else { unreachable!() };
    assert_eq!(h.agent_id, "test-agent");
    shutdown.cancel();
}

#[tokio::test]
async fn client_certificate_from_another_ca_is_rejected() {
    let pki = certs_or_skip!("trusted");
    let rogue = certs_or_skip!("rogue");
    let mut cp = FakeCp::start_mtls(None, &pki).await;
    // Trusts the real server, but presents a certificate the server's CA never signed.
    let shutdown = run_agent(mtls_config(cp.addr, &rogue, &pki));
    let seen = cp.drain(2500).await;
    assert!(!got_hello(&seen), "server accepted an untrusted client certificate: {seen:?}");
    shutdown.cancel();
}

#[tokio::test]
async fn agent_refuses_a_server_its_ca_does_not_vouch_for() {
    let pki = certs_or_skip!("real-server");
    let rogue = certs_or_skip!("other-ca");
    let mut cp = FakeCp::start_mtls(None, &pki).await;
    // Client certificate is fine, but the agent trusts a different CA than the server's.
    let shutdown = run_agent(mtls_config(cp.addr, &pki, &rogue));
    let seen = cp.drain(2500).await;
    assert!(!got_hello(&seen), "agent talked to a server it does not trust: {seen:?}");
    shutdown.cancel();
}

#[tokio::test]
async fn plaintext_agent_cannot_reach_an_mtls_server() {
    let pki = certs_or_skip!("plain");
    let mut cp = FakeCp::start_mtls(None, &pki).await;
    let shutdown = run_agent(test_config(cp.addr)); // http://, no TLS
    let seen = cp.drain(2000).await;
    assert!(!got_hello(&seen), "plaintext client got through: {seen:?}");
    shutdown.cancel();
}
