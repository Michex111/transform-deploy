use clap::Parser;
use serde::Deserialize;
use std::{net::SocketAddr, path::PathBuf};

#[derive(Parser, Debug)]
#[command(version, about = "Transform host agent")]
struct Cli {
    /// Optional TOML config file; CLI flags and env vars override it.
    #[arg(long, env = "AGENT_CONFIG")]
    config: Option<PathBuf>,
    #[arg(long, env = "AGENT_LISTEN")]
    listen: Option<SocketAddr>,
    /// Server certificate (PEM)
    #[arg(long, env = "AGENT_TLS_CERT")]
    tls_cert: Option<PathBuf>,
    /// Server private key (PEM)
    #[arg(long, env = "AGENT_TLS_KEY")]
    tls_key: Option<PathBuf>,
    /// CA that signs the control plane's client cert (PEM)
    #[arg(long, env = "AGENT_TLS_CLIENT_CA")]
    tls_client_ca: Option<PathBuf>,
    /// Serve without TLS. Development only.
    #[arg(long, env = "AGENT_INSECURE")]
    insecure: bool,
    /// Docker socket path; defaults to bollard's platform default.
    #[arg(long, env = "AGENT_DOCKER_SOCKET")]
    docker_socket: Option<String>,
}

#[derive(Deserialize, Default)]
struct File {
    listen: Option<SocketAddr>,
    tls_cert: Option<PathBuf>,
    tls_key: Option<PathBuf>,
    tls_client_ca: Option<PathBuf>,
    docker_socket: Option<String>,
}

pub struct Tls {
    pub cert: PathBuf,
    pub key: PathBuf,
    pub client_ca: PathBuf,
}

pub struct Config {
    pub listen: SocketAddr,
    pub tls: Option<Tls>,
    pub docker_socket: Option<String>,
}

impl Config {
    pub fn load() -> anyhow::Result<Self> {
        let cli = Cli::parse();
        let file: File = match &cli.config {
            Some(p) => toml::from_str(&std::fs::read_to_string(p)?)?,
            None => File::default(),
        };
        let listen = cli
            .listen
            .or(file.listen)
            .unwrap_or_else(|| "127.0.0.1:50051".parse().unwrap());
        let (cert, key, ca) = (
            cli.tls_cert.or(file.tls_cert),
            cli.tls_key.or(file.tls_key),
            cli.tls_client_ca.or(file.tls_client_ca),
        );
        let tls = if cli.insecure {
            None
        } else {
            match (cert, key, ca) {
                (Some(cert), Some(key), Some(client_ca)) => Some(Tls { cert, key, client_ca }),
                _ => anyhow::bail!(
                    "mTLS requires tls_cert, tls_key and tls_client_ca (or pass --insecure for development)"
                ),
            }
        };
        Ok(Self { listen, tls, docker_socket: cli.docker_socket.or(file.docker_socket) })
    }
}
