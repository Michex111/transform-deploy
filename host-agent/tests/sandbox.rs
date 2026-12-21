//! Sandboxes against the real Docker daemon: the hardened profile, commands with their own variables and
//! directory, and snapshots pushed to a registry. Opt in with:
//!   DOCKER_TESTS=1 cargo test --test sandbox -- --ignored
//! Touches only containers named transform-x-a9e1... (a sandbox's name is fixed by the protocol) and
//! transform-agent-it-sbx-registry-*, and images under 127.0.0.1:<port>/agent-it/.

mod support;

use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, command_result::Detail, control_message::Payload as In, *},
    Agent,
};

fn enabled() -> bool {
    std::env::var("DOCKER_TESTS").is_ok_and(|v| v == "1")
}

/// Whether the command succeeded, and its standard output (or its error output when it failed).
fn docker(args: &[&str]) -> (bool, String) {
    let out = std::process::Command::new("docker").args(args).output().unwrap();
    let text = if out.status.success() { &out.stdout } else { &out.stderr };
    (out.status.success(), String::from_utf8_lossy(text).trim().to_string())
}

struct Cleanup(Vec<String>);
impl Drop for Cleanup {
    fn drop(&mut self) {
        for c in &self.0 {
            let _ = std::process::Command::new("docker").args(["rm", "-f", c]).output();
        }
    }
}

/// A sandbox app name unique to this test process and tag.
fn sandbox_app(tag: u8) -> String {
    format!("x-a9e1{tag:02x}{:026x}", std::process::id())
}

struct Rig {
    cp: FakeCp,
    shutdown: CancellationToken,
    capabilities: Vec<String>,
}

impl Rig {
    async fn start() -> Self {
        let mut cp = FakeCp::start(None).await;
        let cfg = test_config(cp.addr);
        let shutdown = CancellationToken::new();
        tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
        let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
        let Some(Out::Hello(hello)) = hello.payload else { unreachable!() };
        Self { cp, shutdown, capabilities: hello.capabilities }
    }

    async fn run(&mut self, id: &str, payload: In, secs: u64) -> AgentMessage {
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(payload) }).await;
        loop {
            let m = self.cp.recv_where(secs, |o| matches!(o, Out::Result(_) | Out::Error(_))).await;
            if m.request_id == id {
                return m;
            }
        }
    }

    async fn deploy(&mut self, app: &str) {
        let d = DeployContainer { app: app.into(), image: "busybox".into(), command: vec!["sleep".into(), "600".into()], ..Default::default() };
        let done = self.run(&format!("deploy-{app}"), In::DeployContainer(d), 120).await;
        assert!(matches!(done.payload, Some(Out::Result(_))), "{done:?}");
    }

    /// Runs a command to its end and returns what it printed.
    async fn exec(&mut self, id: &str, app: &str, cmd: &[&str], env: &[&str], workdir: &str) -> String {
        let start = ExecStart {
            app: app.into(),
            command: cmd.iter().map(ToString::to_string).collect(),
            env: env.iter().map(ToString::to_string).collect(),
            workdir: workdir.into(),
            ..Default::default()
        };
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(In::ExecStart(start)) }).await;
        let mut out = String::new();
        loop {
            let m = self.cp.recv_where(30, |o| matches!(o, Out::ExecOutput(_) | Out::Result(_) | Out::Error(_))).await;
            if m.request_id != id {
                continue;
            }
            match m.payload {
                Some(Out::ExecOutput(o)) => out.push_str(&String::from_utf8_lossy(&o.data)),
                Some(Out::Result(_)) => return out,
                other => panic!("the command failed: {other:?}"),
            }
        }
    }
}

macro_rules! docker_test {
    ($name:ident, $body:expr) => {
        #[tokio::test]
        #[ignore = "needs Docker; set DOCKER_TESTS=1"]
        async fn $name() {
            if !enabled() {
                eprintln!("skipped: DOCKER_TESTS != 1");
                return;
            }
            $body.await
        }
    };
}

docker_test!(a_sandbox_runs_hardened_and_its_commands_get_their_variables_and_directory, async {
    let app = sandbox_app(1);
    let _c = Cleanup(vec![format!("transform-{app}")]);
    let mut rig = Rig::start().await;
    for cap in ["sandbox", "snapshot", "exec_env"] {
        assert!(rig.capabilities.iter().any(|c| c == cap), "{cap} missing from {:?}", rig.capabilities);
    }
    rig.deploy(&app).await;
    let (ok, caps) = docker(&["inspect", "-f", "{{json .HostConfig.CapDrop}} {{json .HostConfig.CapAdd}} {{.HostConfig.Init}}", &format!("transform-{app}")]);
    assert!(ok, "{caps}");
    assert!(caps.starts_with(r#"["ALL"]"#) && caps.contains("CHOWN") && caps.ends_with("true"), "{caps}");
    assert!(!caps.contains("NET_RAW"), "{caps}");

    let out = rig.exec("e1", &app, &["/bin/sh", "-c", "echo $GREETING; pwd"], &["GREETING=hello there"], "/tmp").await;
    assert_eq!(out, "hello there\n/tmp\n");
    // The variables are the command's, not the container's.
    let out = rig.exec("e2", &app, &["/bin/sh", "-c", "echo [$GREETING]"], &[], "").await;
    assert_eq!(out, "[]\n");
    // Raw sockets are gone: ping needs NET_RAW (busybox falls back to an unprivileged ICMP socket only when the
    // kernel allows it, so look at the capability set itself).
    let out = rig.exec("e3", &app, &["/bin/sh", "-c", "grep CapEff /proc/self/status"], &[], "").await;
    let eff = u64::from_str_radix(out.split_whitespace().last().unwrap(), 16).unwrap();
    assert_eq!(eff & (1 << 13), 0, "NET_RAW is in the effective set: {out}");
    assert_ne!(eff & 1, 0, "CHOWN was kept: {out}");
    rig.shutdown.cancel();
});

docker_test!(a_snapshot_is_pushed_to_the_registry_and_can_be_run, async {
    let app = sandbox_app(2);
    let reg = format!("transform-agent-it-sbx-registry-{}", std::process::id());
    let _c = Cleanup(vec![format!("transform-{app}"), reg.clone()]);
    let (ok, out) = docker(&["run", "-d", "--name", &reg, "-p", "127.0.0.1::5000", "registry:3"]);
    assert!(ok, "{out}");
    let (_, port) = docker(&["port", &reg, "5000/tcp"]);
    let addr = port.lines().next().unwrap().to_string();
    // Give the registry a moment to listen.
    for _ in 0..50 {
        if std::net::TcpStream::connect(&addr).is_ok() {
            break;
        }
        tokio::time::sleep(std::time::Duration::from_millis(100)).await;
    }

    let mut rig = Rig::start().await;
    rig.deploy(&app).await;
    rig.exec("w", &app, &["/bin/sh", "-c", "mkdir -p /workspace && echo kept > /workspace/note"], &[], "").await;
    let image = format!("{addr}/agent-it/snap-{}:v1", std::process::id());
    let snap = SnapshotContainer { app: app.clone(), image: image.clone(), registry_auth: String::new() };
    let done = rig.run("snap", In::SnapshotContainer(snap), 120).await;
    let Some(Out::Result(CommandResult { detail: Some(Detail::Snapshot(r)), .. })) = done.payload else { panic!("{done:?}") };
    assert!(r.size_bytes > 0, "{r:?}");
    assert!(r.digest.starts_with("sha256:"), "{r:?}");
    let (local, _) = docker(&["image", "inspect", &image]);
    assert!(!local, "the host kept a copy of the snapshot");

    let (ok, out) = docker(&["run", "--rm", &image, "cat", "/workspace/note"]);
    assert!(ok, "{out}");
    assert_eq!(out, "kept");
    let _ = docker(&["rmi", &image]);

    // Only sandboxes are snapshotted.
    let not = SnapshotContainer { app: "agent-it-not-a-sandbox".into(), image, registry_auth: String::new() };
    let done = rig.run("snap2", In::SnapshotContainer(not), 30).await;
    assert!(matches!(done.payload, Some(Out::Error(_))), "{done:?}");
    rig.shutdown.cancel();
});
