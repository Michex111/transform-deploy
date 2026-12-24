#![allow(dead_code)]
//! In-process control plane for tests: records what the agent sends and lets
//! the test push commands back.

use std::{
    net::SocketAddr,
    sync::{Arc, Mutex},
    time::Duration,
};
use tokio::{net::TcpListener, sync::mpsc, task::JoinHandle};
use tokio_stream::wrappers::{ReceiverStream, TcpListenerStream};
use tokio_util::sync::CancellationToken;
use tonic::{
    transport::{Certificate, Identity, Server, ServerTlsConfig},
    Request, Response, Status, Streaming,
};
use transform_agent::{
    config::Config,
    pb::{
        agent_message::Payload as Out,
        control_plane_server::{ControlPlane, ControlPlaneServer},
        AgentMessage, ControlMessage,
    },
};

type CommandTx = mpsc::Sender<Result<ControlMessage, Status>>;

struct Svc {
    seen: mpsc::UnboundedSender<AgentMessage>,
    commands: Arc<Mutex<Option<CommandTx>>>,
}

#[tonic::async_trait]
impl ControlPlane for Svc {
    type SessionStream = ReceiverStream<Result<ControlMessage, Status>>;

    async fn session(&self, req: Request<Streaming<AgentMessage>>) -> Result<Response<Self::SessionStream>, Status> {
        let mut inbound = req.into_inner();
        let seen = self.seen.clone();
        tokio::spawn(async move {
            while let Ok(Some(m)) = inbound.message().await {
                if seen.send(m).is_err() {
                    break;
                }
            }
        });
        let (tx, rx) = mpsc::channel(64);
        *self.commands.lock().unwrap() = Some(tx);
        Ok(Response::new(ReceiverStream::new(rx)))
    }
}

pub struct FakeCp {
    pub addr: SocketAddr,
    seen: mpsc::UnboundedReceiver<AgentMessage>,
    commands: Arc<Mutex<Option<CommandTx>>>,
    stop: CancellationToken,
    handle: JoinHandle<()>,
}

impl FakeCp {
    /// `addr` of `None` picks a free port.
    pub async fn start(addr: Option<SocketAddr>) -> Self {
        Self::start_inner(addr, None).await
    }

    /// Requires clients to present a certificate signed by `certs.ca`.
    pub async fn start_mtls(addr: Option<SocketAddr>, certs: &Certs) -> Self {
        let tls = ServerTlsConfig::new()
            .identity(Identity::from_pem(std::fs::read(certs.dir.join("server.pem")).unwrap(), std::fs::read(certs.dir.join("server.key")).unwrap()))
            .client_ca_root(Certificate::from_pem(std::fs::read(certs.dir.join("ca.pem")).unwrap()));
        Self::start_inner(addr, Some(tls)).await
    }

    async fn start_inner(addr: Option<SocketAddr>, tls: Option<ServerTlsConfig>) -> Self {
        let listener = TcpListener::bind(addr.unwrap_or_else(|| "127.0.0.1:0".parse().unwrap())).await.unwrap();
        let addr = listener.local_addr().unwrap();
        let (seen_tx, seen) = mpsc::unbounded_channel();
        let commands = Arc::new(Mutex::new(None));
        let svc = Svc { seen: seen_tx, commands: commands.clone() };
        let stop = CancellationToken::new();
        let stopped = stop.clone();
        let handle = tokio::spawn(async move {
            let mut builder = Server::builder();
            if let Some(tls) = tls {
                builder = builder.tls_config(tls).unwrap();
            }
            builder
                .add_service(ControlPlaneServer::new(svc))
                .serve_with_incoming_shutdown(TcpListenerStream::new(listener), stopped.cancelled())
                .await
                .unwrap();
        });
        Self { addr, seen, commands, stop, handle }
    }

    /// Drops every open stream and frees the port.
    pub async fn stop(self) -> SocketAddr {
        *self.commands.lock().unwrap() = None;
        self.stop.cancel();
        self.handle.abort();
        let _ = self.handle.await;
        self.addr
    }

    pub async fn send(&self, msg: ControlMessage) {
        let tx = self.commands.lock().unwrap().clone().expect("no agent connected");
        tx.send(Ok(msg)).await.unwrap();
    }

    /// Everything the agent sends during the next `millis`, in order.
    pub async fn drain(&mut self, millis: u64) -> Vec<AgentMessage> {
        let mut seen = Vec::new();
        let end = tokio::time::Instant::now() + Duration::from_millis(millis);
        while let Ok(Some(m)) = tokio::time::timeout_at(end, self.seen.recv()).await {
            seen.push(m);
        }
        seen
    }

    /// Next agent message matching `pred`; earlier non-matching ones are discarded.
    pub async fn recv_where(&mut self, secs: u64, pred: impl Fn(&Out) -> bool) -> AgentMessage {
        let wait = async {
            loop {
                let m = self.seen.recv().await.expect("fake control plane closed");
                if m.payload.as_ref().is_some_and(&pred) {
                    return m;
                }
            }
        };
        tokio::time::timeout(Duration::from_secs(secs), wait).await.expect("timed out waiting for message")
    }
}

static NEXT: std::sync::atomic::AtomicU32 = std::sync::atomic::AtomicU32::new(0);

/// Each call gets its own state directory so parallel tests don't share files.
pub fn test_config(addr: SocketAddr) -> Config {
    let n = NEXT.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
    Config {
        control_plane_url: format!("http://{addr}"),
        agent_id: "test-agent".into(),
        tls: None,
        docker_socket: None,
        state_dir: std::env::temp_dir().join(format!("transform-agent-test-{}-{n}", std::process::id())),
        heartbeat: Duration::from_millis(100),
        // Off unless a test asks for metrics, to keep other tests quiet.
        metrics_interval: Duration::ZERO,
        // Off unless a test asks for shipped logs.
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

/// A set of dev certificates made by `scripts/gen-dev-certs.sh`.
pub struct Certs {
    pub dir: std::path::PathBuf,
}

impl Certs {
    /// `None` when openssl is not installed, so callers can skip.
    pub fn generate(tag: &str) -> Option<Self> {
        let dir = std::env::temp_dir().join(format!("transform-agent-certs-{tag}-{}", std::process::id()));
        std::fs::remove_dir_all(&dir).ok();
        let script = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("scripts/gen-dev-certs.sh");
        let out = std::process::Command::new(script).arg(&dir).arg("test-agent").output().ok()?;
        assert!(out.status.success(), "gen-dev-certs.sh failed: {}", String::from_utf8_lossy(&out.stderr));
        Some(Self { dir })
    }
}

impl Drop for Certs {
    fn drop(&mut self) {
        std::fs::remove_dir_all(&self.dir).ok();
    }
}

/// Agent config that dials `addr` over TLS. `agent` supplies the client
/// certificate and `trust` supplies the CA used to verify the server.
pub fn mtls_config(addr: SocketAddr, agent: &Certs, trust: &Certs) -> Config {
    let mut cfg = test_config(addr);
    cfg.control_plane_url = format!("https://{addr}");
    cfg.tls = Some(transform_agent::config::Tls {
        cert: agent.dir.join("agent.pem"),
        key: agent.dir.join("agent.key"),
        ca: trust.dir.join("ca.pem"),
        domain: Some("localhost".into()),
    });
    cfg
}
