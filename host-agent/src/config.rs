use clap::Parser;
use serde::Deserialize;
use std::{collections::BTreeMap, net::IpAddr, path::PathBuf, time::Duration};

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
    /// Most log lines per second shipped for one app, the rest are counted and dropped; 0 turns log
    /// shipping off. Default 500.
    #[arg(long, env = "AGENT_LOG_LINES_PER_SEC")]
    log_lines_per_sec: Option<u32>,
    /// Seconds an exec may sit with no input and no output before it is ended. Default 1800.
    #[arg(long, env = "AGENT_EXEC_IDLE_SECS")]
    exec_idle_secs: Option<u64>,
    /// Seconds an exec may run in all. Default 7200.
    #[arg(long, env = "AGENT_EXEC_MAX_SECS")]
    exec_max_secs: Option<u64>,
    /// Turn off running commands inside containers (the "exec" capability). On by default.
    #[arg(long, env = "AGENT_EXEC", num_args = 0..=1, default_missing_value = "true")]
    exec: Option<bool>,
    /// The address other machines reach this host on; container ports are published
    /// there only. Default: this machine's own address, when it is a private one.
    #[arg(long, env = "AGENT_PRIVATE_IP")]
    private_ip: Option<IpAddr>,
    /// Scheduling labels this host announces, `key=value,key=value`.
    #[arg(long, env = "AGENT_LABELS")]
    labels: Option<String>,
    /// OCI runtime for sandbox containers (for example gVisor's `runsc`, registered with Docker). Default:
    /// Docker's own, with the sandbox hardening profile.
    #[arg(long, env = "AGENT_SANDBOX_RUNTIME")]
    sandbox_runtime: Option<String>,
    /// Turn off sandboxes (the "sandbox" and "snapshot" capabilities). On by default.
    #[arg(long, env = "AGENT_SANDBOXES", num_args = 0..=1, default_missing_value = "true")]
    sandboxes: Option<bool>,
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
    log_lines_per_sec: Option<u32>,
    exec_idle_secs: Option<u64>,
    exec_max_secs: Option<u64>,
    exec: Option<bool>,
    private_ip: Option<IpAddr>,
    labels: Option<BTreeMap<String, String>>,
    sandbox_runtime: Option<String>,
    sandboxes: Option<bool>,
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
    /// Most log lines shipped per second for one app; 0 = log shipping is off.
    pub log_lines_per_sec: u32,
    /// Commands run inside containers on request (a shell). Off removes the "exec" capability.
    pub exec: bool,
    /// An exec with no input and no output for this long is ended.
    pub exec_idle: Duration,
    /// An exec is ended after this long whatever it is doing.
    pub exec_max: Duration,
    /// Published container ports are bound here, and the control plane is told it.
    pub private_ip: Option<IpAddr>,
    /// Announced to the control plane for scheduling.
    pub labels: BTreeMap<String, String>,
    /// Sandboxes run here (the "sandbox" and "snapshot" capabilities).
    pub sandboxes: bool,
    /// The OCI runtime sandbox containers use; `None` = Docker's default.
    pub sandbox_runtime: Option<String>,
}

/// `key=value,key=value`. Keys and values are letters, digits and `._/-`, at most 63 characters.
pub fn parse_labels(s: &str) -> anyhow::Result<BTreeMap<String, String>> {
    let ok = |t: &str| !t.is_empty() && t.len() <= 63 && t.chars().all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '_' | '/' | '-'));
    let mut out = BTreeMap::new();
    for pair in s.split(',').map(str::trim).filter(|p| !p.is_empty()) {
        let (k, v) = pair.split_once('=').ok_or_else(|| anyhow::anyhow!("label {pair:?} is not key=value"))?;
        let (k, v) = (k.trim(), v.trim());
        if !ok(k) || !ok(v) {
            anyhow::bail!("label {pair:?}: keys and values are 1-63 characters of letters, digits and . _ / -");
        }
        out.insert(k.to_string(), v.to_string());
    }
    Ok(out)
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
            log_lines_per_sec: cli.log_lines_per_sec.or(file.log_lines_per_sec).unwrap_or(500),
            exec: cli.exec.or(file.exec).unwrap_or(true),
            exec_idle: Duration::from_secs(cli.exec_idle_secs.or(file.exec_idle_secs).unwrap_or(1800)),
            exec_max: Duration::from_secs(cli.exec_max_secs.or(file.exec_max_secs).unwrap_or(7200)),
            private_ip: cli.private_ip.or(file.private_ip),
            sandboxes: cli.sandboxes.or(file.sandboxes).unwrap_or(true),
            sandbox_runtime: cli.sandbox_runtime.or(file.sandbox_runtime).filter(|r| !r.is_empty()),
            labels: match cli.labels {
                Some(l) => parse_labels(&l)?,
                None => match file.labels {
                    Some(l) => parse_labels(&l.iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join(","))?,
                    None => BTreeMap::new(),
                },
            },
        })
    }
}
