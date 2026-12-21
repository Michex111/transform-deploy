//! Persistent volumes, against the real Docker daemon. Opt in with:
//!   DOCKER_TESTS=1 cargo test --test volumes -- --ignored
//! Only touches containers named transform-agent-it-* and volumes named transform-vol-it*.

mod support;

use std::time::{Duration, Instant};
use support::{test_config, FakeCp};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    config::Config,
    conn,
    pb::{agent_message::Payload as Out, command_result::Detail, control_message::Payload as In, *},
    Agent,
};

fn enabled() -> bool {
    std::env::var("DOCKER_TESTS").is_ok_and(|v| v == "1")
}

fn docker(args: &[&str]) -> std::process::Output {
    std::process::Command::new("docker").args(args).output().unwrap()
}

/// Removes the test's container and volumes even when an assertion fails.
struct Cleanup {
    app: String,
    volumes: Vec<String>,
}
impl Drop for Cleanup {
    fn drop(&mut self) {
        for name in [format!("transform-{}", self.app), format!("transform-{}-PREV", self.app)] {
            docker(&["rm", "-f", &name]);
        }
        for v in &self.volumes {
            docker(&["volume", "rm", "-f", v]);
        }
    }
}

struct Rig {
    cp: FakeCp,
    app: String,
    vol: String,
    shutdown: CancellationToken,
    state_dir: std::path::PathBuf,
    _cleanup: Cleanup,
    cfg: Config,
}

fn volume_name(tag: &str) -> String {
    format!("transform-vol-it{}{}", tag, std::process::id())
}

impl Rig {
    async fn start(tag: &str, tweak: impl FnOnce(&mut Config)) -> Self {
        let app = format!("agent-it-vol-{tag}-{}", std::process::id());
        let vol = volume_name(tag);
        let cleanup = Cleanup { app: app.clone(), volumes: vec![vol.clone()] };
        let mut cp = FakeCp::start(None).await;
        let mut cfg = test_config(cp.addr);
        tweak(&mut cfg);
        let state_dir = cfg.state_dir.clone();
        let shutdown = CancellationToken::new();
        tokio::spawn(conn::run(Agent::new(cfg.clone()).unwrap(), shutdown.clone()));
        let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
        let Some(Out::Hello(hello)) = hello.payload else { unreachable!() };
        assert!(hello.capabilities.iter().any(|c| c == "volumes"), "{:?}", hello.capabilities);
        Self { cp, app, vol, shutdown, state_dir, _cleanup: cleanup, cfg }
    }

    fn deploy_msg(&self, command: &[&str], mount: &str) -> DeployContainer {
        DeployContainer {
            app: self.app.clone(),
            image: "busybox".into(),
            command: command.iter().map(ToString::to_string).collect(),
            volumes: vec![VolumeMount { name: self.vol.clone(), mount_path: mount.into(), size_bytes: 1 << 30 }],
            ..Default::default()
        }
    }

    async fn send(&mut self, id: &str, p: In) -> AgentMessage {
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(p) }).await;
        let id = id.to_string();
        let m = self.cp.recv_where(120, move |o| matches!(o, Out::Result(_) | Out::Error(_))).await;
        assert_eq!(m.request_id, id);
        m
    }

    async fn deploy(&mut self, id: &str, d: DeployContainer) -> AgentMessage {
        self.send(id, In::DeployContainer(d)).await
    }

    /// Runs a command in the container and returns what it printed and its status.
    async fn sh(&mut self, id: &str, script: &str) -> (String, i32) {
        let start = ExecStart { app: self.app.clone(), command: vec!["sh".into(), "-c".into(), script.into()], tty: false, cols: 0, rows: 0, ..Default::default() };
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(In::ExecStart(start)) }).await;
        let mut out = String::new();
        loop {
            let m = self.cp.recv_where(60, |o| matches!(o, Out::ExecOutput(_) | Out::Result(_) | Out::Error(_))).await;
            if m.request_id != id {
                continue;
            }
            match m.payload {
                Some(Out::ExecOutput(o)) => out.push_str(&String::from_utf8_lossy(&o.data)),
                Some(Out::Result(CommandResult { detail: Some(Detail::Exec(r)), .. })) => return (out, r.exit_code),
                other => panic!("the command did not run: {other:?}"),
            }
        }
    }

    async fn stop(self) {
        self.shutdown.cancel();
        std::fs::remove_dir_all(self.state_dir).ok();
    }
}

fn ok(m: &AgentMessage) {
    assert!(matches!(m.payload, Some(Out::Result(_))), "{m:?}");
}

fn error_code(m: &AgentMessage) -> ErrorCode {
    match &m.payload {
        Some(Out::Error(e)) => ErrorCode::try_from(e.code).unwrap(),
        other => panic!("not an error: {other:?}"),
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

const SLEEP: &[&str] = &["sleep", "600"];

docker_test!(data_survives_a_redeploy_and_a_stop_that_removes_the_container, async {
    let mut rig = Rig::start("redeploy", |_| {}).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    assert_eq!(rig.sh("w", "echo remembered > /data/note && cat /data/note").await, ("remembered\n".to_string(), 0));
    // The volume is ours, and labelled so.
    assert_eq!(String::from_utf8_lossy(&docker(&["volume", "inspect", "-f", "{{index .Labels \"transform.managed\"}}", &rig.vol]).stdout).trim(), "true");

    // A new release (a different command, so the container really is replaced) sees the data, at another path too.
    ok(&rig.deploy("d2", rig.deploy_msg(&["sleep", "601"], "/data")).await);
    assert_eq!(rig.sh("r", "cat /data/note").await, ("remembered\n".to_string(), 0));
    ok(&rig.deploy("d3", rig.deploy_msg(&["sleep", "602"], "/elsewhere")).await);
    assert_eq!(rig.sh("r2", "cat /elsewhere/note").await, ("remembered\n".to_string(), 0));

    // Stopping and removing the container leaves the volume, and the next deploy finds the data.
    ok(&rig.send("s", In::StopContainer(StopContainer { app: rig.app.clone(), remove: true })).await);
    assert!(docker(&["volume", "inspect", &rig.vol]).status.success(), "stopping a container removed its volume");
    ok(&rig.deploy("d4", rig.deploy_msg(SLEEP, "/data")).await);
    assert_eq!(rig.sh("r3", "cat /data/note").await, ("remembered\n".to_string(), 0));
    rig.stop().await;
});

docker_test!(a_failed_deploy_rolls_back_to_a_container_that_still_has_the_data, async {
    let mut rig = Rig::start("rollback", |_| {}).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    rig.sh("w", "echo precious > /data/note").await;
    // The new release dies at once.
    let failed = rig.deploy("d2", rig.deploy_msg(&["sh", "-c", "echo crash; exit 1"], "/data")).await;
    assert!(matches!(failed.payload, Some(Out::Error(_))), "{failed:?}");
    assert_eq!(rig.sh("r", "cat /data/note").await, ("precious\n".to_string(), 0), "the old container did not come back with its data");
    rig.stop().await;
});

docker_test!(data_survives_the_agent_restarting, async {
    let mut rig = Rig::start("restart", |_| {}).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    rig.sh("w", "echo still-here > /data/note").await;
    rig.shutdown.cancel();
    tokio::time::sleep(Duration::from_millis(500)).await;
    // A new agent process, with the same state directory and a new connection.
    let mut cp = FakeCp::start(None).await;
    let mut cfg = rig.cfg.clone();
    cfg.control_plane_url = format!("http://{}", cp.addr);
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
    rig.cp = cp;
    rig.shutdown = shutdown;
    assert_eq!(rig.sh("r", "cat /data/note").await, ("still-here\n".to_string(), 0));
    rig.stop().await;
});

docker_test!(what_a_volume_holds_is_reported_with_the_containers_metrics, async {
    let mut rig = Rig::start("usage", |c| c.metrics_interval = Duration::from_secs(1)).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    rig.sh("w", "dd if=/dev/zero of=/data/blob bs=1M count=6 2>/dev/null").await;
    let vol = rig.vol.clone();
    let app = rig.app.clone();
    let end = Instant::now() + Duration::from_secs(40);
    loop {
        let m = rig.cp.recv_where(40, |o| matches!(o, Out::Metrics(_))).await;
        let Some(Out::Metrics(m)) = m.payload else { unreachable!() };
        if let Some(used) = m.containers.iter().filter(|c| c.app == app).flat_map(|c| &c.volumes).find(|v| v.name == vol).map(|v| v.used_bytes) {
            if used >= 6 << 20 {
                assert!(used < 64 << 20, "{used}");
                break;
            }
        }
        assert!(Instant::now() < end, "the volume's usage never reached the metrics");
    }
    rig.stop().await;
});

docker_test!(a_volume_is_removed_only_when_asked_and_never_while_in_use_or_when_not_ours, async {
    let mut rig = Rig::start("remove", |_| {}).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    let rm = |name: &str| In::RemoveVolume(RemoveVolume { name: name.into() });
    // In use: refused, and the data is still there.
    rig.sh("w", "echo keep > /data/note").await;
    let vol = rig.vol.clone();
    assert_eq!(error_code(&rig.send("x1", rm(&vol)).await), ErrorCode::InvalidArgument);
    assert_eq!(rig.sh("r", "cat /data/note").await, ("keep\n".to_string(), 0));
    // Not in use any more: removed, and asking again is fine.
    ok(&rig.send("s", In::StopContainer(StopContainer { app: rig.app.clone(), remove: true })).await);
    ok(&rig.send("x2", rm(&vol)).await);
    assert!(!docker(&["volume", "inspect", &vol]).status.success());
    ok(&rig.send("x3", rm(&vol)).await);
    // A volume this agent did not make is not its to remove; nor is a name it would not make.
    let foreign = volume_name("foreign");
    assert!(docker(&["volume", "create", &foreign]).status.success());
    let _c = Cleanup { app: "none".into(), volumes: vec![foreign.clone()] };
    assert_eq!(error_code(&rig.send("x4", rm(&foreign)).await), ErrorCode::AlreadyExists);
    assert!(docker(&["volume", "inspect", &foreign]).status.success());
    assert_eq!(error_code(&rig.send("x5", rm("some-other-volume")).await), ErrorCode::InvalidArgument);
    rig.stop().await;
});

docker_test!(a_deploy_that_cannot_have_its_volume_leaves_the_running_container_alone, async {
    let mut rig = Rig::start("refuse", |_| {}).await;
    ok(&rig.deploy("d1", rig.deploy_msg(SLEEP, "/data")).await);
    // A volume of that name that is not ours.
    let foreign = volume_name("occupied");
    assert!(docker(&["volume", "create", &foreign]).status.success());
    let _c = Cleanup { app: "none".into(), volumes: vec![foreign.clone()] };
    let mut d = rig.deploy_msg(&["sleep", "700"], "/data");
    d.volumes[0].name = foreign;
    assert_eq!(error_code(&rig.deploy("d2", d).await), ErrorCode::AlreadyExists);
    // Paths and names that are not acceptable.
    for (name, path) in [(rig.vol.clone(), "/proc/x"), (rig.vol.clone(), "data"), ("bad".to_string(), "/data")] {
        let mut d = rig.deploy_msg(SLEEP, "/data");
        d.volumes[0].name = name;
        d.volumes[0].mount_path = path.into();
        assert_eq!(error_code(&rig.deploy("d3", d).await), ErrorCode::InvalidArgument, "{path}");
    }
    // The first container never stopped.
    assert_eq!(rig.sh("r", "echo alive").await, ("alive\n".to_string(), 0));
    let started = String::from_utf8_lossy(&docker(&["inspect", "-f", "{{.State.Running}}", &format!("transform-{}", rig.app)]).stdout).trim().to_string();
    assert_eq!(started, "true");
    rig.stop().await;
});
