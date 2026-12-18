//! What a container is allowed to be: its limits, its network, the address its
//! ports are bound to, and its labels. Everything here is pure, so the rules a
//! multi-tenant host depends on can be tested without Docker.

use crate::{
    error::AgentError,
    pb::{PortMapping, Resources, VolumeMount},
};
use std::{collections::HashMap, net::IpAddr};

/// Docker names for per-group networks: `transform-net-<network>`.
pub const NETWORK_PREFIX: &str = "transform-net-";
/// Label on networks this agent created; anything else is not ours.
pub const LABEL_NETWORK: &str = "transform.network";

/// Capabilities every container loses, on top of Docker's default set being
/// otherwise unchanged. None of them is needed by an application, and each
/// helps an attacker: raw sockets (spoofing, ARP), device nodes, chroot escapes,
/// forging audit records, and file capabilities.
pub const DROPPED_CAPS: [&str; 5] = ["NET_RAW", "MKNOD", "SYS_CHROOT", "AUDIT_WRITE", "SETFCAP"];

/// Docker refuses less than 6 MiB.
pub const MIN_MEMORY: u64 = 6 * 1024 * 1024;
const MAX_NANO_CPUS: u64 = 1024 * 1_000_000_000;
const MAX_MEMORY: u64 = 1 << 50;
const MAX_PIDS: u32 = 4_194_304;

const MAX_LABELS: usize = 32;
const MAX_LABEL_KEY: usize = 128;
const MAX_LABEL_VALUE: usize = 256;

/// Resource limits as Docker wants them (`None` = unlimited).
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Limits {
    pub nano_cpus: Option<i64>,
    pub memory: Option<i64>,
    /// Equal to `memory` when that is set: no swap, so the limit is the limit.
    pub memory_swap: Option<i64>,
    pub pids: Option<i64>,
}

pub fn limits(r: Option<&Resources>) -> Result<Limits, AgentError> {
    let Some(r) = r else { return Ok(Limits::default()) };
    if r.nano_cpus > MAX_NANO_CPUS {
        return Err(AgentError::InvalidArgument(format!("nano_cpus {} is more than {MAX_NANO_CPUS}", r.nano_cpus)));
    }
    if r.memory_bytes != 0 && !(MIN_MEMORY..=MAX_MEMORY).contains(&r.memory_bytes) {
        return Err(AgentError::InvalidArgument(format!(
            "memory_bytes {} must be 0 (no limit) or between {MIN_MEMORY} and {MAX_MEMORY}",
            r.memory_bytes
        )));
    }
    if r.pids_limit > MAX_PIDS {
        return Err(AgentError::InvalidArgument(format!("pids_limit {} is more than {MAX_PIDS}", r.pids_limit)));
    }
    // 0 means "no limit" in the protocol and must stay unset for Docker, where 0 can mean something else.
    let some = |v: u64| (v != 0).then_some(v as i64);
    let memory = some(r.memory_bytes);
    Ok(Limits { nano_cpus: some(r.nano_cpus), memory, memory_swap: memory, pids: some(u64::from(r.pids_limit)) })
}

/// The Docker network for a group, or `None` for the default bridge.
pub fn network_name(network: &str) -> Result<Option<String>, AgentError> {
    if network.is_empty() {
        return Ok(None);
    }
    let ok = network.len() <= 48
        && network.starts_with(|c: char| c.is_ascii_lowercase() || c.is_ascii_digit())
        && network.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-');
    if !ok {
        return Err(AgentError::InvalidArgument(
            "network must be 1-48 chars of a-z, 0-9 and '-', starting with a letter or digit".into(),
        ));
    }
    Ok(Some(format!("{NETWORK_PREFIX}{network}")))
}

/// The address each port is bound to, in the order of `ports`. `None` = every interface.
pub fn bind_addresses(ports: &[PortMapping]) -> Result<Vec<Option<IpAddr>>, AgentError> {
    ports
        .iter()
        .map(|p| {
            if p.host_ip.is_empty() {
                return Ok(None);
            }
            let ip: IpAddr = p
                .host_ip
                .parse()
                .map_err(|_| AgentError::InvalidArgument(format!("host_ip {:?} is not an IP address", p.host_ip)))?;
            if ip.is_multicast() {
                return Err(AgentError::InvalidArgument(format!("host_ip {ip} is a multicast address")));
            }
            Ok(Some(ip))
        })
        .collect()
}

/// Where a health check reaches the container: the address the first port is
/// bound to, or this machine when that is every interface.
pub fn probe_host(bind: &[Option<IpAddr>]) -> String {
    match bind.first() {
        Some(Some(ip)) if !ip.is_unspecified() => ip.to_string(),
        _ => "127.0.0.1".to_string(),
    }
}

/// Labels from the control plane, checked. Keys under `transform.` belong to the agent.
pub fn extra_labels(labels: &HashMap<String, String>) -> Result<HashMap<String, String>, AgentError> {
    if labels.len() > MAX_LABELS {
        return Err(AgentError::InvalidArgument(format!("at most {MAX_LABELS} labels")));
    }
    for (k, v) in labels {
        let bad = k.is_empty()
            || k.len() > MAX_LABEL_KEY
            || v.len() > MAX_LABEL_VALUE
            || k.chars().chain(v.chars()).any(char::is_control);
        if bad {
            return Err(AgentError::InvalidArgument(format!("label {k:?} is empty, too long or has control characters")));
        }
        if k.to_ascii_lowercase().starts_with("transform.") {
            return Err(AgentError::InvalidArgument(format!("label {k:?} is reserved: the \"transform.\" prefix belongs to the agent")));
        }
    }
    Ok(labels.clone())
}

/// Most arguments, and the longest one, of a start command from the control plane.
pub const MAX_COMMAND_ARGS: usize = 50;
pub const MAX_COMMAND_ARG: usize = 4096;

/// The start command that replaces the image's, checked. Empty keeps the image's own. It is passed to
/// Docker as an argument list, never through a shell, so the only things to refuse are what cannot be
/// an argument (NUL) and what is a mistake or an attack on the agent's memory (too much).
pub fn command(args: &[String]) -> Result<Vec<String>, AgentError> {
    if args.len() > MAX_COMMAND_ARGS {
        return Err(AgentError::InvalidArgument(format!("a command has at most {MAX_COMMAND_ARGS} arguments")));
    }
    if args.first().is_some_and(String::is_empty) {
        return Err(AgentError::InvalidArgument("the command's first argument (the program) is empty".into()));
    }
    for a in args {
        if a.len() > MAX_COMMAND_ARG || a.contains('\0') {
            return Err(AgentError::InvalidArgument(format!("a command argument is longer than {MAX_COMMAND_ARG} bytes or contains NUL")));
        }
    }
    Ok(args.to_vec())
}

/// A private-range address: the only kind the agent will pick for itself.
pub fn is_private(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let o = v4.octets();
            v4.is_private() || (o[0] == 100 && (64..128).contains(&o[1]))
        }
        IpAddr::V6(v6) => (v6.segments()[0] & 0xfe00) == 0xfc00,
    }
}

/// Docker names for persistent volumes: `transform-vol-<id>`.
pub const VOLUME_PREFIX: &str = "transform-vol-";
const MAX_VOLUMES: usize = 4;
/// Places a volume may not cover: they are the container's own.
const RESERVED_MOUNTS: [&str; 4] = ["/", "/proc", "/sys", "/dev"];

pub fn volume_name(name: &str) -> Result<(), AgentError> {
    let id = name.strip_prefix(VOLUME_PREFIX).unwrap_or("");
    if (6..=40).contains(&id.len()) && id.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit()) {
        Ok(())
    } else {
        Err(AgentError::InvalidArgument(format!("volume {name:?} must be {VOLUME_PREFIX} and 6-40 lowercase letters or digits")))
    }
}

/// The volumes to mount, checked: names this agent would make, simple absolute paths that are not the container's own, no two
/// volumes at one place.
pub fn volumes(list: &[VolumeMount]) -> Result<Vec<(String, String)>, AgentError> {
    if list.len() > MAX_VOLUMES {
        return Err(AgentError::InvalidArgument(format!("a container mounts at most {MAX_VOLUMES} volumes")));
    }
    let mut out: Vec<(String, String)> = Vec::new();
    for v in list {
        volume_name(&v.name)?;
        let p = v.mount_path.as_str();
        let simple = p.len() <= 255
            && p.starts_with('/')
            && p.chars().all(|c| c.is_ascii_alphanumeric() || matches!(c, '/' | '.' | '_' | '-'))
            && !p.split('/').skip(1).any(|part| part.is_empty() && p != "/" || part == "." || part == "..");
        if !simple {
            return Err(AgentError::InvalidArgument(format!("mount path {p:?} must be a simple absolute path")));
        }
        if RESERVED_MOUNTS.iter().any(|r| p == *r || (*r != "/" && p.starts_with(&format!("{r}/")))) {
            return Err(AgentError::InvalidArgument(format!("mount path {p:?} is part of the container itself")));
        }
        if out.iter().any(|(n, path)| *n == v.name || path == p) {
            return Err(AgentError::InvalidArgument("two volumes share a name or a mount path".into()));
        }
        out.push((v.name.clone(), p.to_string()));
    }
    Ok(out)
}
