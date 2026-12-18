//! A tiny interactive control plane for trying the agent by hand.
//!
//!   cargo run --example fake_cp -- --insecure
//!   cargo run --example fake_cp -- --tls-cert dev-certs/server.pem --tls-key dev-certs/server.key --tls-client-ca dev-certs/ca.pem
//!
//! Prints everything the agent sends and turns lines typed on stdin into
//! commands for the most recently connected agent. Type `help` for the list.

use clap::Parser;
use std::{
    net::SocketAddr,
    path::PathBuf,
    sync::{
        atomic::{AtomicU32, Ordering},
        Arc, Mutex,
    },
};
use tokio::{io::AsyncBufReadExt, sync::mpsc};
use tokio_stream::wrappers::ReceiverStream;
use tonic::{
    transport::{Certificate, Identity, Server, ServerTlsConfig},
    Request, Response, Status, Streaming,
};
use transform_agent::pb::{
    agent_message::Payload as Out,
    control_message::Payload as In,
    control_plane_server::{ControlPlane, ControlPlaneServer},
    *,
};

#[derive(Parser)]
struct Args {
    #[arg(long, default_value = "127.0.0.1:7443")]
    listen: SocketAddr,
    #[arg(long)]
    tls_cert: Option<PathBuf>,
    #[arg(long)]
    tls_key: Option<PathBuf>,
    /// CA that must have signed the agent's client certificate.
    #[arg(long)]
    tls_client_ca: Option<PathBuf>,
    #[arg(long)]
    insecure: bool,
    /// Also print heartbeats and metrics.
    #[arg(long)]
    verbose: bool,
}

type Commands = Arc<Mutex<Option<mpsc::Sender<Result<ControlMessage, Status>>>>>;

struct Svc {
    commands: Commands,
    verbose: bool,
}

#[tonic::async_trait]
impl ControlPlane for Svc {
    type SessionStream = ReceiverStream<Result<ControlMessage, Status>>;

    async fn session(&self, req: Request<Streaming<AgentMessage>>) -> Result<Response<Self::SessionStream>, Status> {
        let mut inbound = req.into_inner();
        let verbose = self.verbose;
        println!("-- agent connected");
        tokio::spawn(async move {
            while let Ok(Some(m)) = inbound.message().await {
                if let Some(line) = describe(&m, verbose) {
                    println!("<- {line}");
                }
            }
            println!("-- agent disconnected");
        });
        let (tx, rx) = mpsc::channel(64);
        *self.commands.lock().unwrap() = Some(tx);
        Ok(Response::new(ReceiverStream::new(rx)))
    }
}

fn describe(m: &AgentMessage, verbose: bool) -> Option<String> {
    let id = &m.request_id;
    Some(match m.payload.as_ref()? {
        Out::Hello(h) => format!("hello agent={} version={} host={} caps={:?} apps={:?}", h.agent_id, h.agent_version, h.hostname, h.capabilities, h.apps.iter().map(|a| format!("{}:{}", a.app, a.state)).collect::<Vec<_>>()),
        Out::Heartbeat(h) if verbose => format!("heartbeat inflight={}", h.inflight),
        Out::Heartbeat(_) => return None,
        Out::Metrics(x) if verbose => {
            let h = x.host.unwrap_or_default();
            format!(
                "metrics cpu={:.1}% mem={}/{} disk={}/{} load={:.2} containers={:?}",
                h.cpu_pct, h.mem_used, h.mem_total, h.disk_used, h.disk_total, h.load1,
                x.containers.iter().map(|c| format!("{}:cpu={:.1}%,mem={}", c.app, c.cpu_pct, c.mem_bytes)).collect::<Vec<_>>()
            )
        }
        Out::Metrics(_) => return None,
        Out::Accepted(_) => format!("[{id}] accepted"),
        Out::Progress(p) => format!("[{id}] progress {}: {}", p.phase, p.detail),
        Out::Result(r) => format!("[{id}] result: {} {:?}", r.summary, r.detail),
        Out::Error(e) => format!("[{id}] ERROR {:?}: {}{}", ErrorCode::try_from(e.code).unwrap_or(ErrorCode::Unknown), e.message, if e.detail.is_empty() { String::new() } else { format!("\n--- detail ---\n{}", e.detail) }),
        Out::LogChunk(c) => format!("[{id}] log {:?}: {}", log_stream(c), String::from_utf8_lossy(&c.data).trim_end()),
        Out::ExecOutput(o) => format!("[{id}] exec output {} bytes", o.data.len()),
        Out::LogBatch(b) => format!("log batch {} lines={} dropped={}", b.app, b.records.len(), b.dropped),
        Out::ContainerEvent(e) => format!("container event {} {:?} exit={} suppressed={}", e.app, container_event::Kind::try_from(e.kind).unwrap_or(container_event::Kind::Unspecified), e.exit_code, e.suppressed),
    })
}

fn log_stream(c: &LogChunk) -> log_chunk::Stream {
    log_chunk::Stream::try_from(c.stream).unwrap_or(log_chunk::Stream::Stdout)
}

const HELP: &str = "\
deploy <app> <image> [host:container] [http:/path] [bind:IP] [net:GROUP] [mem:MB] [cpu:N]
                                                     deploy a container (optional port map, HTTP health check,
                                                     address to publish on, isolation group, limits)
status <app>
stop <app> [rm]
logs <app> [follow]
site <site> <artifact_url> <sha256> <bucket> <prefix> [endpoint]
cancel <request_id>
help";

fn parse(line: &str) -> Result<In, String> {
    let w: Vec<&str> = line.split_whitespace().collect();
    let need = |n: usize| if w.len() < n { Err(format!("usage:\n{HELP}")) } else { Ok(()) };
    Ok(match w.first().copied().unwrap_or("") {
        "deploy" => {
            need(3)?;
            let mut d = DeployContainer { app: w[1].into(), image: w[2].into(), ..Default::default() };
            for extra in &w[3..] {
                if let Some(path) = extra.strip_prefix("http:") {
                    d.health = Some(HealthCheck {
                        check: Some(health_check::Check::Http(HttpCheck { port: 0, path: path.into(), expect_status: 0 })),
                        timeout_secs: 30,
                        interval_secs: 1,
                    });
                } else if let Some(ip) = extra.strip_prefix("bind:") {
                    for p in &mut d.ports {
                        p.host_ip = ip.into();
                    }
                } else if let Some(net) = extra.strip_prefix("net:") {
                    d.network = net.into();
                } else if let Some(mb) = extra.strip_prefix("mem:") {
                    d.resources.get_or_insert_with(Default::default).memory_bytes = mb.parse::<u64>().map_err(|_| "bad mem")? << 20;
                } else if let Some(cpu) = extra.strip_prefix("cpu:") {
                    d.resources.get_or_insert_with(Default::default).nano_cpus = (cpu.parse::<f64>().map_err(|_| "bad cpu")? * 1e9) as u64;
                } else if let Some((h, c)) = extra.split_once(':') {
                    d.ports.push(PortMapping { host_port: h.parse().map_err(|_| "bad host port")?, container_port: c.parse().map_err(|_| "bad container port")?, host_ip: String::new() });
                }
            }
            In::DeployContainer(d)
        }
        "status" => { need(2)?; In::ContainerStatus(ContainerStatus { app: w[1].into() }) }
        "stop" => { need(2)?; In::StopContainer(StopContainer { app: w[1].into(), remove: w.get(2) == Some(&"rm") }) }
        "logs" => { need(2)?; In::StreamLogs(StreamLogs { app: w[1].into(), follow: w.get(2) == Some(&"follow"), ..Default::default() }) }
        "site" => {
            need(6)?;
            In::DeployStaticSite(DeployStaticSite {
                site: w[1].into(),
                artifact_url: w[2].into(),
                sha256: w[3].into(),
                target: Some(S3Target { bucket: w[4].into(), prefix: w[5].into(), region: "us-east-1".into(), endpoint: w.get(6).unwrap_or(&"").to_string() }),
            })
        }
        "cancel" => { need(2)?; In::Cancel(Cancel { target_request_id: w[1].into() }) }
        _ => return Err(format!("commands:\n{HELP}")),
    })
}

#[tokio::main]
async fn main() -> anyhow::Result<()> {
    let args = Args::parse();
    let commands: Commands = Arc::default();
    let mut server = Server::builder();
    if args.insecure {
        println!("serving WITHOUT TLS on {}", args.listen);
    } else {
        let (Some(cert), Some(key), Some(ca)) = (&args.tls_cert, &args.tls_key, &args.tls_client_ca) else {
            anyhow::bail!("pass --tls-cert, --tls-key and --tls-client-ca, or --insecure");
        };
        let tls = ServerTlsConfig::new()
            .identity(Identity::from_pem(std::fs::read(cert)?, std::fs::read(key)?))
            .client_ca_root(Certificate::from_pem(std::fs::read(ca)?));
        server = server.tls_config(tls)?;
        println!("serving mTLS on {} (agents need a certificate signed by {})", args.listen, ca.display());
    }
    println!("type `help` for commands");

    let svc = Svc { commands: commands.clone(), verbose: args.verbose };
    tokio::spawn(async move {
        let next = AtomicU32::new(1);
        let mut lines = tokio::io::BufReader::new(tokio::io::stdin()).lines();
        while let Ok(Some(line)) = lines.next_line().await {
            if line.trim().is_empty() {
                continue;
            }
            if line.trim() == "help" {
                println!("{HELP}");
                continue;
            }
            match parse(&line) {
                Err(e) => println!("{e}"),
                Ok(payload) => {
                    let tx = commands.lock().unwrap().clone();
                    let Some(tx) = tx else { println!("no agent connected"); continue };
                    let id = format!("r{}", next.fetch_add(1, Ordering::Relaxed));
                    println!("-> {id}");
                    if tx.send(Ok(ControlMessage { request_id: id, payload: Some(payload) })).await.is_err() {
                        println!("agent is gone");
                    }
                }
            }
        }
    });
    server.add_service(ControlPlaneServer::new(svc)).serve_with_shutdown(args.listen, async { let _ = tokio::signal::ctrl_c().await; }).await?;
    Ok(())
}
