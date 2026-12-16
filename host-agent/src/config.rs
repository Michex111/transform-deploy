use clap::Parser;
use serde::Deserialize;
use std::{path::PathBuf, time::Duration};

#[derive(Parser, Debug)]
#[command(version, about = "Transform host agent")]
struct Cli {
    /// Optional TOML config file; CLI flags and env vars override it.
    #[arg(long, env = "AGENT_CONFIG")]
    config: Option<PathBuf>,
    /// Control plane URL, e.g. https://cp.example.com:7443
    #[arg(long, env = "AGENT_CONTROL_PLANE_URL")]
    control_plane_url: Option<String>,
    /// Stable id for this host; defaults to the hostname.
    #[arg(long, env = "AGENT_ID")]
    agent_id: Option<String>,
    /// Client certificate presented to the control plane (PEM)
    #[arg(long, env = "AGENT_TLS_CERT")]
    tls_cert: Option<PathBuf>,
    /// Client private key (PEM)
    #[arg(long, env = "AGENT_TLS_KEY")]
    tls_key: Option<PathBuf>,
    /// CA that signed the control plane's server certificate (PEM)
    #[arg(long, env = "AGENT_TLS_CA")]
    tls_ca: Option<PathBuf>,
    /// Server name to verify; defaults to the URL's host.
    #[arg(long, env = "AGENT_TLS_DOMAIN")]
    tls_domain: Option<String>,
    /// Connect without TLS. Development only.
    #[arg(long, env = "AGENT_INSECURE")]
    insecure: bool,
    /// Docker socket path; defaults to bollard's platform default.
    #[arg(long, env = "AGENT_DOCKER_SOCKET")]
    docker_socket: Option<String>,
    /// Directory for the agent's persistent state.
    #[arg(long, env = "AGENT_STATE_DIR")]
    state_dir: Option<PathBuf>,
    /// Heartbeat interval in seconds.
    #[arg(long, env = "AGENT_HEARTBEAT_SECS")]
    heartbeat_secs: Option<u64>,
    /// Seconds between metrics reports; 0 turns them off. Default 30.
    #[arg(long, env = "AGENT_METRICS_INTERVAL_SECS")]
    metrics_interval_secs: Option<u64>,
}

#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
struct File {
    control_plane_url: Option<String>,
    agent_id: Option<String>,
    tls_cert: Option<PathBuf>,
    tls_key: Option<PathBuf>,
    tls_ca: Option<PathBuf>,
    tls_domain: Option<String>,
    docker_socket: Option<String>,
    state_dir: Option<PathBuf>,
    heartbeat_secs: Option<u64>,
    metrics_interval_secs: Option<u64>,
}

#[derive(Clone, Debug)]
pub struct Tls {
    pub cert: PathBuf,
    pub key: PathBuf,
    pub ca: PathBuf,
    pub domain: Option<String>,
}

#[derive(Clone, Debug)]
pub struct Config {
    pub control_plane_url: String,
    pub agent_id: String,
    pub tls: Option<Tls>,
    pub docker_socket: Option<String>,
    pub state_dir: PathBuf,
    pub heartbeat: Duration,
    /// `Duration::ZERO` disables metrics.
    pub metrics_interval: Duration,
}

impl Config {
    pub fn load() -> anyhow::Result<Self> {
        let cli = Cli::parse();
        let file: File = match &cli.config {
            Some(p) => toml::from_str(&std::fs::read_to_string(p)?)?,
            None => File::default(),
        };
        let control_plane_url = cli
            .control_plane_url
            .or(file.control_plane_url)
            .ok_or_else(|| anyhow::anyhow!("control_plane_url is required"))?;
        let agent_id = match cli.agent_id.or(file.agent_id) {
            Some(id) => id,
            None => hostname::get()?.to_string_lossy().into_owned(),
        };
        let (cert, key, ca) = (
            cli.tls_cert.or(file.tls_cert),
            cli.tls_key.or(file.tls_key),
            cli.tls_ca.or(file.tls_ca),
        );
        let tls = if cli.insecure {
            None
        } else {
            match (cert, key, ca) {
                (Some(cert), Some(key), Some(ca)) => Some(Tls {
                    cert,
                    key,
                    ca,
                    domain: cli.tls_domain.or(file.tls_domain),
                }),
                _ => anyhow::bail!(
                    "mTLS requires tls_cert, tls_key and tls_ca (or pass --insecure for development)"
                ),
            }
        };
        Ok(Self {
            control_plane_url,
            agent_id,
            tls,
            docker_socket: cli.docker_socket.or(file.docker_socket),
            state_dir: cli
                .state_dir
                .or(file.state_dir)
                .unwrap_or_else(|| PathBuf::from("/var/lib/transform-agent")),
            heartbeat: Duration::from_secs(cli.heartbeat_secs.or(file.heartbeat_secs).unwrap_or(15)),
            metrics_interval: Duration::from_secs(cli.metrics_interval_secs.or(file.metrics_interval_secs).unwrap_or(30)),
        })
    }
}
