use crate::{
    dispatch::{message, Dispatcher},
    pb::{agent_message::Payload as Out, control_plane_client::ControlPlaneClient, *},
    Agent,
};
use anyhow::Context;
use std::{
    sync::Arc,
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use tokio::{sync::mpsc, time};
use tokio_stream::wrappers::ReceiverStream;
use tokio_util::sync::CancellationToken;
use tonic::transport::{Certificate, Channel, ClientTlsConfig, Endpoint, Identity};

const OUTBOUND_CAPACITY: usize = 1024;
const BACKOFF_MIN: Duration = Duration::from_secs(1);
const BACKOFF_MAX: Duration = Duration::from_secs(60);

/// Connects, serves commands, and reconnects with backoff until `shutdown`.
pub async fn run(agent: Arc<Agent>, shutdown: CancellationToken) {
    let mut backoff = BACKOFF_MIN;
    while !shutdown.is_cancelled() {
        match session(&agent, &shutdown).await {
            Ok(()) => backoff = BACKOFF_MIN, // was connected; start the ladder over
            Err(e) => tracing::warn!(error = %format!("{e:#}"), "control plane session failed"),
        }
        if shutdown.is_cancelled() {
            break;
        }
        let wait = with_jitter(backoff);
        tracing::info!(secs = wait.as_secs_f32(), "reconnecting");
        tokio::select! {
            _ = shutdown.cancelled() => break,
            _ = time::sleep(wait) => {}
        }
        backoff = (backoff * 2).min(BACKOFF_MAX);
    }
}

/// +/-20% jitter without pulling in a rng crate.
fn with_jitter(d: Duration) -> Duration {
    let nanos = SystemTime::now().duration_since(UNIX_EPOCH).map(|t| t.subsec_nanos()).unwrap_or(0);
    let factor = 0.8 + (nanos % 400) as f64 / 1000.0;
    d.mul_f64(factor)
}

async fn connect(agent: &Agent) -> anyhow::Result<Channel> {
    let mut endpoint = Endpoint::from_shared(agent.cfg.control_plane_url.clone())
        .context("invalid control_plane_url")?
        .connect_timeout(Duration::from_secs(10))
        .tcp_keepalive(Some(Duration::from_secs(30)))
        .http2_keep_alive_interval(Duration::from_secs(20))
        .keep_alive_timeout(Duration::from_secs(10))
        .keep_alive_while_idle(true);
    if let Some(t) = &agent.cfg.tls {
        let identity = Identity::from_pem(std::fs::read(&t.cert)?, std::fs::read(&t.key)?);
        let mut tls = ClientTlsConfig::new()
            .identity(identity)
            .ca_certificate(Certificate::from_pem(std::fs::read(&t.ca)?));
        if let Some(d) = &t.domain {
            tls = tls.domain_name(d.clone());
        }
        endpoint = endpoint.tls_config(tls)?;
    }
    Ok(endpoint.connect().await?)
}

/// What this host is running, for the control plane to reconcile against.
/// Docker is the truth for what exists; the state file adds apps we deployed
/// whose container has vanished (reported as "missing").
async fn managed_apps(agent: &Agent) -> Vec<ManagedApp> {
    let mut apps: Vec<ManagedApp> = match agent.docker.list_managed().await {
        Ok(list) => list
            .into_iter()
            .map(|c| ManagedApp { app: c.app, container_id: c.id, image: c.image, state: c.state })
            .collect(),
        Err(e) => {
            tracing::warn!(error = %e, "could not list containers for Hello");
            Vec::new()
        }
    };
    for (app, rec) in agent.state.all().await {
        if !apps.iter().any(|a| a.app == app) {
            apps.push(ManagedApp { app, container_id: rec.container_id, image: rec.image, state: "missing".into() });
        }
    }
    apps
}

async fn hello(agent: &Agent) -> AgentMessage {
    let mut capabilities: Vec<String> =
        ["container", "logs", "static_site", "metrics", "command", "container_events", "volumes", "sleep"].map(String::from).to_vec();
    if agent.cfg.log_lines_per_sec > 0 {
        capabilities.push("log_ship".into());
    }
    if agent.cfg.exec {
        capabilities.push("exec".into());
        capabilities.push("exec_env".into());
    }
    if agent.cfg.sandboxes {
        capabilities.push("sandbox".into());
        capabilities.push("snapshot".into());
    }
    message(
        "",
        Out::Hello(Hello {
            agent_id: agent.cfg.agent_id.clone(),
            agent_version: env!("CARGO_PKG_VERSION").to_string(),
            hostname: hostname::get().map(|h| h.to_string_lossy().into_owned()).unwrap_or_default(),
            capabilities,
            apps: managed_apps(agent).await,
            host: Some(crate::host::info(&agent.cfg)),
        }),
    )
}

/// One connected stretch. `Ok` means we were connected and it ended; `Err`
/// means we never got going or hit a transport error.
async fn session(agent: &Arc<Agent>, shutdown: &CancellationToken) -> anyhow::Result<()> {
    let channel = connect(agent).await?;
    let mut client = ControlPlaneClient::new(channel);

    let (tx, rx) = mpsc::channel(OUTBOUND_CAPACITY);
    tx.send(hello(agent).await).await?; // queued before the stream opens, so it goes first
    let mut inbound = client.session(ReceiverStream::new(rx)).await?.into_inner();
    tracing::info!(agent_id = %agent.cfg.agent_id, "connected to control plane");

    let session_token = shutdown.child_token();
    let dispatcher = Dispatcher::new(agent.clone(), tx.clone(), session_token.clone());
    tokio::spawn(crate::metrics::run(agent.clone(), tx.clone(), session_token.clone()));
    tokio::spawn(crate::logship::run(agent.clone(), tx.clone(), session_token.clone()));
    tokio::spawn(crate::events::run(agent.clone(), tx.clone(), session_token.clone()));
    let mut beat = time::interval(agent.cfg.heartbeat);
    beat.set_missed_tick_behavior(time::MissedTickBehavior::Delay);
    beat.tick().await; // first tick is immediate; Hello already announced us

    let result = loop {
        tokio::select! {
            _ = shutdown.cancelled() => break Ok(()),
            _ = beat.tick() => {
                let hb = Heartbeat {
                    unix_ms: SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_millis() as i64).unwrap_or(0),
                    inflight: dispatcher.inflight(),
                };
                if tx.send(message("", Out::Heartbeat(hb))).await.is_err() {
                    break Err(anyhow::anyhow!("outbound stream closed"));
                }
            }
            msg = inbound.message() => match msg {
                Ok(Some(m)) => dispatcher.handle(m),
                Ok(None) => { tracing::info!("control plane closed the stream"); break Ok(()); }
                Err(status) => break Err(anyhow::anyhow!("stream error: {status}")),
            }
        }
    };
    session_token.cancel(); // abort commands that can no longer report back
    result
}
