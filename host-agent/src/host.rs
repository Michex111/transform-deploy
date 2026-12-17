//! What this machine is, reported to the control plane in Hello.

use crate::{config::Config, isolation::is_private, pb::HostInfo};
use std::net::{IpAddr, UdpSocket};
use sysinfo::System;

pub fn info(cfg: &Config) -> HostInfo {
    // Unknown (0) when the machine cannot be read; the control plane then keeps what it had.
    let (cpus, mem_total) = match System::new() {
        Ok(mut sys) => {
            sys.refresh_memory();
            sys.refresh_cpu_usage(); // fills in the CPU list
            (u32::try_from(sys.cpus().len()).unwrap_or(0), sys.total_memory())
        }
        Err(_) => (0, 0),
    };
    HostInfo {
        cpus,
        mem_total,
        private_ip: cfg.private_ip.or_else(detect_private_ip).map(|ip| ip.to_string()).unwrap_or_default(),
        labels: cfg.labels.iter().map(|(k, v)| (k.clone(), v.clone())).collect(),
    }
}

/// The address this machine uses to reach other machines, if it is a private one.
/// "Connecting" a UDP socket only asks the kernel for a route; nothing is sent.
fn detect_private_ip() -> Option<IpAddr> {
    let sock = UdpSocket::bind("0.0.0.0:0").ok()?;
    sock.connect("192.0.2.1:9").ok()?;
    let ip = sock.local_addr().ok()?.ip();
    is_private(ip).then_some(ip)
}
