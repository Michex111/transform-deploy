//! The rules a multi-tenant host depends on, without Docker.
use std::{collections::HashMap, net::IpAddr};
use transform_agent::{
    config::parse_labels,
    isolation::*,
    pb::{PortMapping, Resources},
};

fn res(nano_cpus: u64, memory_bytes: u64, pids_limit: u32) -> Resources {
    Resources { nano_cpus, memory_bytes, pids_limit }
}

#[test]
fn no_resources_means_no_limits() {
    assert_eq!(limits(None).unwrap(), Limits::default());
    assert_eq!(limits(Some(&res(0, 0, 0))).unwrap(), Limits::default(), "zero is 'unlimited', not 'zero'");
}

#[test]
fn limits_are_passed_through_and_swap_is_disabled() {
    let l = limits(Some(&res(500_000_000, 256 << 20, 512))).unwrap();
    assert_eq!(l.nano_cpus, Some(500_000_000));
    assert_eq!(l.memory, Some(256 << 20));
    assert_eq!(l.memory_swap, l.memory, "swap equal to memory means no swap");
    assert_eq!(l.pids, Some(512));
    // Only some limits: the others stay off, and swap is not touched without a memory limit.
    let l = limits(Some(&res(0, 0, 100))).unwrap();
    assert_eq!((l.nano_cpus, l.memory, l.memory_swap, l.pids), (None, None, None, Some(100)));
}

#[test]
fn absurd_limits_are_refused() {
    assert!(limits(Some(&res(0, MIN_MEMORY - 1, 0))).is_err(), "Docker's minimum is 6 MiB");
    assert!(limits(Some(&res(0, MIN_MEMORY, 0))).is_ok());
    assert!(limits(Some(&res(u64::MAX, 0, 0))).is_err());
    assert!(limits(Some(&res(0, u64::MAX, 0))).is_err(), "must not wrap into a negative i64");
    assert!(limits(Some(&res(0, 0, u32::MAX))).is_err());
}

#[test]
fn networks_are_named_from_a_safe_alphabet() {
    assert_eq!(network_name("").unwrap(), None);
    assert_eq!(network_name("0c4e-9f").unwrap().as_deref(), Some("transform-net-0c4e-9f"));
    let uuid = "7b1f0f3e-8f4a-4c55-9a71-0d0c5f6f2a11";
    assert!(network_name(uuid).is_ok(), "an organization id fits");
    for bad in ["-a", "A", "a_b", "a.b", "a b", "a/b", "../x", "a:b", &"x".repeat(49), "bridge\n"] {
        assert!(network_name(bad).is_err(), "{bad:?}");
    }
}

fn pm(ip: &str) -> PortMapping {
    PortMapping { host_port: 20000, container_port: 80, host_ip: ip.into() }
}

#[test]
fn ports_bind_where_they_are_told() {
    let all = bind_addresses(&[pm(""), pm("10.1.2.3"), pm("::1"), pm("0.0.0.0")]).unwrap();
    assert_eq!(all[0], None);
    assert_eq!(all[1], Some("10.1.2.3".parse().unwrap()));
    assert_eq!(all[2], Some("::1".parse().unwrap()));
    assert_eq!(all[3], Some("0.0.0.0".parse().unwrap()));
    for bad in ["localhost", "10.1.2", "10.1.2.3:80", "224.0.0.1", " 10.1.2.3", "10.1.2.3/8"] {
        assert!(bind_addresses(&[pm(bad)]).is_err(), "{bad:?}");
    }
}

#[test]
fn health_checks_follow_the_bound_address() {
    let ip = |s: &str| Some(s.parse::<IpAddr>().unwrap());
    assert_eq!(probe_host(&[]), "127.0.0.1");
    assert_eq!(probe_host(&[None]), "127.0.0.1");
    assert_eq!(probe_host(&[ip("0.0.0.0")]), "127.0.0.1", "'every interface' includes loopback");
    assert_eq!(probe_host(&[ip("::")]), "127.0.0.1");
    assert_eq!(probe_host(&[ip("10.1.2.3"), None]), "10.1.2.3");
    assert_eq!(probe_host(&[ip("fd00::5")]), "fd00::5");
}

#[test]
fn the_transform_label_prefix_is_the_agents() {
    let l = |pairs: &[(&str, &str)]| pairs.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect::<HashMap<_, _>>();
    assert!(extra_labels(&l(&[("team", "payments"), ("com.example/x", "1")])).is_ok());
    for k in ["transform.managed", "transform.app", "Transform.Managed", "transform.anything"] {
        assert!(extra_labels(&l(&[(k, "false")])).is_err(), "{k}");
    }
    assert!(extra_labels(&l(&[("transformer", "ok")])).is_ok(), "only the dotted prefix is reserved");
    assert!(extra_labels(&l(&[("", "x")])).is_err());
    assert!(extra_labels(&l(&[("k", "line\nbreak")])).is_err());
    assert!(extra_labels(&l(&[(&"k".repeat(129), "v")])).is_err());
    assert!(extra_labels(&l(&[("k", &"v".repeat(257))])).is_err());
    let many: HashMap<String, String> = (0..33).map(|i| (format!("k{i}"), "v".into())).collect();
    assert!(extra_labels(&many).is_err());
}

#[test]
fn only_private_addresses_are_picked_automatically() {
    for ip in ["10.0.0.5", "172.16.3.4", "172.31.255.1", "192.168.1.9", "100.64.0.1", "100.127.255.254", "fd12:3456::1"] {
        assert!(is_private(ip.parse().unwrap()), "{ip}");
    }
    for ip in ["8.8.8.8", "172.32.0.1", "100.128.0.1", "100.63.0.1", "127.0.0.1", "169.254.169.254", "2001:db8::1", "::1"] {
        assert!(!is_private(ip.parse().unwrap()), "{ip}");
    }
}

#[test]
fn every_container_loses_the_capabilities_attackers_use() {
    for cap in ["NET_RAW", "MKNOD", "SYS_CHROOT", "AUDIT_WRITE", "SETFCAP"] {
        assert!(DROPPED_CAPS.contains(&cap), "{cap}");
    }
    assert!(!DROPPED_CAPS.contains(&"NET_BIND_SERVICE"), "applications bind low ports");
}

#[test]
fn labels_in_the_agent_config() {
    let l = parse_labels("pool=prod, zone=eu-1,disk=ssd").unwrap();
    assert_eq!(l.len(), 3);
    assert_eq!(l["zone"], "eu-1");
    assert!(parse_labels("").unwrap().is_empty());
    assert!(parse_labels("a=b,,c=d").unwrap().len() == 2);
    for bad in ["novalue", "=x", "x=", "a b=c", "a=b c", "a=b=c", &format!("k={}", "v".repeat(64))] {
        assert!(parse_labels(bad).is_err(), "{bad:?}");
    }
}

#[test]
fn a_start_command_is_checked_and_passed_on_untouched() {
    assert!(command(&[]).unwrap().is_empty(), "no command keeps the image's");
    let args: Vec<String> = ["node", "-e", "console.log('$HOME && ls')", ""].iter().map(|s| (*s).to_string()).collect();
    assert_eq!(command(&args).unwrap(), args, "no shell, so nothing is rewritten and an empty argument is allowed after the program");

    let program_missing = vec![String::new(), "x".to_string()];
    assert!(command(&program_missing).is_err());
    assert!(command(&vec!["a".to_string(); MAX_COMMAND_ARGS + 1]).is_err());
    assert!(command(&vec!["a".to_string(); MAX_COMMAND_ARGS]).is_ok());
    assert!(command(&["x".repeat(MAX_COMMAND_ARG + 1)]).is_err());
    assert!(command(&["x".repeat(MAX_COMMAND_ARG)]).is_ok());
    assert!(command(&["a\0b".to_string()]).is_err());
}

// ---------------------------------------------------------------- volumes

fn vol(name: &str, path: &str) -> transform_agent::pb::VolumeMount {
    transform_agent::pb::VolumeMount { name: name.into(), mount_path: path.into(), size_bytes: 1 << 30 }
}

#[test]
fn volumes_are_named_the_way_this_agent_makes_them() {
    for ok in ["transform-vol-abc123", "transform-vol-0123456789abcdef0123456789abcdef"] {
        assert!(volume_name(ok).is_ok(), "{ok}");
    }
    for bad in ["", "data", "transform-vol-", "transform-vol-abc", "transform-vol-ABC123", "transform-vol-abc123/../x", "transform-vol-abc_123", "transform-vol-0123456789abcdef0123456789abcdef0123456789"] {
        assert!(volume_name(bad).is_err(), "{bad}");
    }
}

#[test]
fn a_volume_goes_to_a_simple_absolute_path_that_is_not_the_containers_own() {
    let ok = volumes(&[vol("transform-vol-abc123", "/data"), vol("transform-vol-def456", "/var/lib/app-1/x_y.z")]).unwrap();
    assert_eq!(ok, vec![("transform-vol-abc123".to_string(), "/data".to_string()), ("transform-vol-def456".to_string(), "/var/lib/app-1/x_y.z".to_string())]);
    assert!(volumes(&[]).unwrap().is_empty());
    for bad in ["data", "", "/data/", "/a//b", "/a/./b", "/a/../b", "/da:ta", "/my data", "/data,ro", "/", "/proc", "/proc/1", "/sys/fs", "/dev/shm"] {
        assert!(volumes(&[vol("transform-vol-abc123", bad)]).is_err(), "{bad:?}");
    }
    // Names that merely start like a reserved place are fine.
    assert!(volumes(&[vol("transform-vol-abc123", "/procs")]).is_ok());
    assert!(volumes(&[vol("transform-vol-abc123", "/devices/x")]).is_ok());
}

#[test]
fn volumes_cannot_collide_or_pile_up() {
    assert!(volumes(&[vol("transform-vol-abc123", "/a"), vol("transform-vol-abc123", "/b")]).is_err(), "one volume twice");
    assert!(volumes(&[vol("transform-vol-abc123", "/a"), vol("transform-vol-def456", "/a")]).is_err(), "two volumes at one path");
    let many: Vec<_> = (0..5).map(|i| vol(&format!("transform-vol-abc12{i}"), &format!("/v{i}"))).collect();
    assert!(volumes(&many).is_err());
    assert!(volumes(&many[..4]).is_ok());
    assert!(volumes(&[vol("not-ours", "/data")]).is_err());
}

#[test]
fn sandboxes_are_known_by_their_name_and_hardened() {
    let id = "x-0123456789abcdef0123456789abcdef";
    assert!(is_sandbox(id));
    for not in ["s-0123456789ab", "x-0123", "x-0123456789ABCDEF0123456789abcdef", "x-0123456789abcdef0123456789abcdeg", "xx-0123456789abcdef0123456789abcdef"] {
        assert!(!is_sandbox(not), "{not}");
    }
    assert_eq!(hardening("s-0123456789ab", Some("runsc")), Hardening::default(), "a service is never given the sandbox profile or runtime");
    assert_eq!(hardening(id, None), Hardening { sandbox: true, runtime: None });
    assert_eq!(hardening(id, Some("runsc")), Hardening { sandbox: true, runtime: Some("runsc".into()) });
    assert!(!SANDBOX_CAPS.contains(&"NET_RAW") && !SANDBOX_CAPS.contains(&"SYS_ADMIN"));
}

#[test]
fn exec_variables_and_directories_are_checked() {
    assert_eq!(exec_env(&["A=1".into(), "_B=x=y".into(), "C=".into()]).unwrap().len(), 3);
    for bad in ["A", "=1", "1A=x", "A-B=x", "A=\0"] {
        assert!(exec_env(&[bad.to_string()]).is_err(), "{bad:?}");
    }
    assert!(exec_env(&vec!["A=1".to_string(); MAX_EXEC_ENV + 1]).is_err());
    assert!(exec_env(&[format!("A={}", "x".repeat(MAX_EXEC_ENV_LEN))]).is_err());
    assert_eq!(workdir("").unwrap(), None);
    assert_eq!(workdir("/workspace").unwrap().as_deref(), Some("/workspace"));
    assert!(workdir("workspace").is_err() && workdir("/a\0").is_err());
}

#[test]
fn a_snapshot_names_one_tag_of_one_repository() {
    assert_eq!(snapshot_ref("reg.example:5000/org/snap:v1").unwrap(), ("reg.example:5000/org/snap".into(), "v1".into()));
    for bad in ["snap:v1", "reg/snap", "reg/snap@sha256:00", "reg/Snap:v1", "reg/snap:", "reg/snap:-x", "reg//snap:v1", "reg/snap:a b"] {
        assert!(snapshot_ref(bad).is_err(), "{bad:?}");
    }
}
