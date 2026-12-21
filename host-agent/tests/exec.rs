//! Commands run inside containers, against the real Docker daemon. Opt in with:
//!   DOCKER_TESTS=1 cargo test --test exec -- --ignored
//! Only touches containers named transform-agent-it-*.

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

struct Cleanup(String);
impl Drop for Cleanup {
    fn drop(&mut self) {
        let _ = std::process::Command::new("docker").args(["rm", "-f", &format!("transform-{}", self.0)]).output();
    }
}

struct Rig {
    cp: FakeCp,
    app: String,
    shutdown: CancellationToken,
    _cleanup: Cleanup,
    state_dir: std::path::PathBuf,
    /// What the agent said it can do when it connected.
    capabilities: Vec<String>,
}

impl Rig {
    /// An agent with a running container to run commands in.
    async fn start(tag: &str, tweak: impl FnOnce(&mut Config)) -> Self {
        let app = format!("agent-it-exec-{tag}-{}", std::process::id());
        let cleanup = Cleanup(app.clone());
        let mut cp = FakeCp::start(None).await;
        let mut cfg = test_config(cp.addr);
        tweak(&mut cfg);
        let state_dir = cfg.state_dir.clone();
        let shutdown = CancellationToken::new();
        tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
        let hello = cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;
        let Some(Out::Hello(hello)) = hello.payload else { unreachable!() };
        let mut rig = Self { cp, app, shutdown, _cleanup: cleanup, state_dir, capabilities: hello.capabilities };
        let deploy = DeployContainer { app: rig.app.clone(), image: "busybox".into(), command: vec!["sleep".into(), "600".into()], ..Default::default() };
        rig.cp.send(ControlMessage { request_id: "deploy".into(), payload: Some(In::DeployContainer(deploy)) }).await;
        let done = rig.cp.recv_where(120, |o| matches!(o, Out::Result(_) | Out::Error(_))).await;
        assert!(matches!(done.payload, Some(Out::Result(_))), "{done:?}");
        rig
    }

    async fn exec(&self, id: &str, command: &[&str], tty: bool) {
        let start = ExecStart { app: self.app.clone(), command: command.iter().map(ToString::to_string).collect(), tty, cols: 80, rows: 24, ..Default::default() };
        self.cp.send(ControlMessage { request_id: id.into(), payload: Some(In::ExecStart(start)) }).await;
    }

    async fn input(&self, id: &str, data: &str, eof: bool) {
        let m = ExecInput { target_request_id: id.into(), data: data.as_bytes().to_vec(), eof };
        self.cp.send(ControlMessage { request_id: String::new(), payload: Some(In::ExecInput(m)) }).await;
    }

    async fn resize(&self, id: &str, cols: u32, rows: u32) {
        let m = ExecResize { target_request_id: id.into(), cols, rows };
        self.cp.send(ControlMessage { request_id: String::new(), payload: Some(In::ExecResize(m)) }).await;
    }

    /// Reads output of `id` until it has said `needle`; returns everything read.
    async fn until(&mut self, id: &str, needle: &str, secs: u64) -> String {
        let mut got = String::new();
        let end = Instant::now() + Duration::from_secs(secs);
        while !got.contains(needle) {
            let left = end.saturating_duration_since(Instant::now());
            assert!(!left.is_zero(), "never saw {needle:?}; got {got:?}");
            let m = self.cp.recv_where(left.as_secs().max(1), |o| matches!(o, Out::ExecOutput(_) | Out::Error(_))).await;
            match m.payload {
                Some(Out::ExecOutput(o)) if m.request_id == id => got.push_str(&String::from_utf8_lossy(&o.data)),
                Some(Out::Error(e)) if m.request_id == id => panic!("the command failed while waiting for {needle:?}: {e:?} (got {got:?})"),
                _ => {}
            }
        }
        got
    }

    /// All output of `id` up to its end, and how it ended.
    async fn finish(&mut self, id: &str, secs: u64) -> (String, String, AgentMessage) {
        let (mut out, mut err) = (String::new(), String::new());
        loop {
            let m = self.cp.recv_where(secs, |o| matches!(o, Out::ExecOutput(_) | Out::Result(_) | Out::Error(_))).await;
            if m.request_id != id {
                continue;
            }
            match &m.payload {
                Some(Out::ExecOutput(o)) => {
                    let text = String::from_utf8_lossy(&o.data);
                    if o.stream == log_chunk::Stream::Stderr as i32 { err.push_str(&text) } else { out.push_str(&text) }
                }
                _ => return (out, err, m),
            }
        }
    }

    async fn stop(self) {
        self.shutdown.cancel();
        std::fs::remove_dir_all(self.state_dir).ok();
    }
}

fn exit_code(m: &AgentMessage) -> i32 {
    match &m.payload {
        Some(Out::Result(CommandResult { detail: Some(Detail::Exec(r)), .. })) => r.exit_code,
        other => panic!("not an exec result: {other:?}"),
    }
}

fn error_code(m: &AgentMessage) -> ErrorCode {
    match &m.payload {
        Some(Out::Error(e)) => ErrorCode::try_from(e.code).unwrap(),
        other => panic!("not an error: {other:?}"),
    }
}

fn ps(app: &str) -> String {
    let out = std::process::Command::new("docker").args(["exec", &format!("transform-{app}"), "ps"]).output().unwrap();
    String::from_utf8_lossy(&out.stdout).into_owned()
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

docker_test!(a_command_prints_on_two_streams_and_reports_its_exit_code, async {
    let mut rig = Rig::start("streams", |_| {}).await;
    assert!(rig.capabilities.iter().any(|c| c == "exec"), "{:?}", rig.capabilities);
    rig.exec("e1", &["/bin/sh", "-c", "echo hello; echo oops >&2; exit 3"], false).await;
    let (out, err, last) = rig.finish("e1", 30).await;
    assert_eq!((out.as_str(), err.as_str()), ("hello\n", "oops\n"));
    assert_eq!(exit_code(&last), 3);
    rig.stop().await;
});

docker_test!(input_reaches_the_command_and_end_of_input_ends_it, async {
    let mut rig = Rig::start("input", |_| {}).await;
    rig.exec("e1", &["cat"], false).await;
    rig.input("e1", "ping\n", false).await;
    assert!(rig.until("e1", "ping", 20).await.contains("ping"));
    rig.input("e1", "pong\n", true).await;
    let (out, _, last) = rig.finish("e1", 20).await;
    assert_eq!(out, "pong\n");
    assert_eq!(exit_code(&last), 0);
    rig.stop().await;
});

docker_test!(a_terminal_session_runs_a_shell_follows_resizes_and_returns_its_status, async {
    let mut rig = Rig::start("tty", |_| {}).await;
    rig.exec("t1", &[], true).await;
    rig.input("t1", "echo $((6*7))\n", false).await;
    rig.until("t1", "42", 20).await;
    rig.input("t1", "stty size\n", false).await;
    rig.until("t1", "24 80", 20).await;
    rig.resize("t1", 100, 30).await;
    tokio::time::sleep(Duration::from_millis(300)).await;
    rig.input("t1", "stty size\n", false).await;
    rig.until("t1", "30 100", 20).await;
    rig.input("t1", "exit 5\n", false).await;
    let (_, _, last) = rig.finish("t1", 20).await;
    assert_eq!(exit_code(&last), 5);
    rig.stop().await;
});

docker_test!(the_end_of_input_to_a_terminal_session_does_not_cut_off_its_output, async {
    let mut rig = Rig::start("ttyeof", |_| {}).await;
    rig.exec("t1", &[], true).await;
    // Everything at once, then the end of input: as a script piping into a terminal session does.
    rig.input("t1", "echo $((6*7))\nexit 3\n", true).await;
    let (out, _, last) = rig.finish("t1", 30).await;
    assert!(out.contains("42"), "the output was cut off: {out:?}");
    assert_eq!(exit_code(&last), 3);
    rig.stop().await;
});

docker_test!(cancel_kills_the_command_with_or_without_a_terminal, async {
    let mut rig = Rig::start("cancel", |_| {}).await;
    for (id, tty, secs) in [("c1", false, "301"), ("c2", true, "302")] {
        rig.exec(id, &["sleep", secs], tty).await;
        tokio::time::sleep(Duration::from_millis(800)).await;
        assert!(ps(&rig.app).contains(&format!("sleep {secs}")), "it never started: {}", ps(&rig.app));
        rig.cp.send(ControlMessage { request_id: format!("x-{id}"), payload: Some(In::Cancel(Cancel { target_request_id: id.into() })) }).await;
        let (_, _, last) = rig.finish(id, 20).await;
        assert_eq!(error_code(&last), ErrorCode::Cancelled);
        tokio::time::sleep(Duration::from_millis(500)).await;
        assert!(!ps(&rig.app).contains(&format!("sleep {secs}")), "still running after cancel: {}", ps(&rig.app));
    }
    rig.stop().await;
});

docker_test!(a_session_nobody_uses_and_a_session_that_never_ends_are_both_ended, async {
    let mut rig = Rig::start("limits", |c| {
        c.exec_idle = Duration::from_secs(2);
        c.exec_max = Duration::from_secs(5);
    })
    .await;
    rig.exec("i1", &["cat"], false).await;
    let started = Instant::now();
    let (_, _, last) = rig.finish("i1", 20).await;
    assert_eq!(error_code(&last), ErrorCode::TimedOut);
    assert!(started.elapsed() >= Duration::from_secs(2) && started.elapsed() < Duration::from_secs(5), "{:?}", started.elapsed());

    // Output counts as use, so only the total limit ends a chatty command.
    rig.exec("m1", &["/bin/sh", "-c", "while true; do echo tick; sleep 0.3; done"], false).await;
    let started = Instant::now();
    let (_, _, last) = rig.finish("m1", 20).await;
    assert_eq!(error_code(&last), ErrorCode::TimedOut);
    assert!(started.elapsed() >= Duration::from_secs(4), "{:?}", started.elapsed());
    assert!(!ps(&rig.app).contains("while true"), "{}", ps(&rig.app));
    rig.stop().await;
});

docker_test!(at_most_four_sessions_are_open_on_an_app, async {
    let mut rig = Rig::start("slots", |_| {}).await;
    for i in 0..4 {
        rig.exec(&format!("s{i}"), &["cat"], false).await;
    }
    tokio::time::sleep(Duration::from_millis(1500)).await;
    rig.exec("s4", &["cat"], false).await;
    let (_, _, last) = rig.finish("s4", 20).await;
    assert_eq!(error_code(&last), ErrorCode::InvalidArgument);
    // Ending one makes room.
    rig.input("s0", "", true).await;
    rig.finish("s0", 20).await;
    rig.exec("s5", &["echo", "room"], false).await;
    let (out, _, last) = rig.finish("s5", 20).await;
    assert_eq!(out, "room\n");
    assert_eq!(exit_code(&last), 0);
    rig.stop().await;
});

docker_test!(output_is_held_to_about_a_megabyte_a_second_and_arrives_whole, async {
    let mut rig = Rig::start("throttle", |_| {}).await;
    rig.exec("o1", &["/bin/sh", "-c", "head -c 3500000 /dev/zero | tr '\\0' 'x'"], false).await;
    let started = Instant::now();
    let (out, _, last) = rig.finish("o1", 60).await;
    assert_eq!(out.len(), 3_500_000);
    assert_eq!(exit_code(&last), 0);
    assert!(started.elapsed() >= Duration::from_secs(2), "not held back: {:?}", started.elapsed());
    rig.stop().await;
});

docker_test!(only_a_running_container_the_agent_manages_is_entered, async {
    let mut rig = Rig::start("refuse", |_| {}).await;
    // Missing.
    let missing = ExecStart { app: "agent-it-exec-nothing-here".into(), ..Default::default() };
    rig.cp.send(ControlMessage { request_id: "r1".into(), payload: Some(In::ExecStart(missing)) }).await;
    assert_eq!(error_code(&rig.finish("r1", 20).await.2), ErrorCode::NotFound);
    // Not ours: a container with the name an app would have, made without our label.
    let foreign = format!("agent-it-exec-foreign-{}", std::process::id());
    let _cleanup = Cleanup(foreign.clone());
    let made = std::process::Command::new("docker").args(["run", "-d", "--name", &format!("transform-{foreign}"), "busybox", "sleep", "120"]).output().unwrap();
    assert!(made.status.success());
    let f = ExecStart { app: foreign.clone(), command: vec!["touch".into(), "/tmp/entered".into()], ..Default::default() };
    rig.cp.send(ControlMessage { request_id: "r2".into(), payload: Some(In::ExecStart(f)) }).await;
    assert_eq!(error_code(&rig.finish("r2", 20).await.2), ErrorCode::AlreadyExists);
    let probe = std::process::Command::new("docker").args(["exec", &format!("transform-{foreign}"), "ls", "/tmp/entered"]).output().unwrap();
    assert!(!probe.status.success(), "a command ran in a container that is not ours");
    // Stopped.
    std::process::Command::new("docker").args(["stop", "-t", "1", &format!("transform-{}", rig.app)]).output().unwrap();
    rig.exec("r3", &["echo", "x"], false).await;
    assert_eq!(error_code(&rig.finish("r3", 20).await.2), ErrorCode::InvalidArgument);
    // A command that cannot be a command.
    rig.exec("r4", &["a\0b"], false).await;
    assert_eq!(error_code(&rig.finish("r4", 20).await.2), ErrorCode::InvalidArgument);
    rig.stop().await;
});

docker_test!(an_agent_told_not_to_run_commands_neither_offers_nor_runs_them, async {
    let mut rig = Rig::start("off", |c| c.exec = false).await;
    assert!(!rig.capabilities.iter().any(|c| c == "exec"), "{:?}", rig.capabilities);
    rig.exec("o1", &["echo", "x"], false).await;
    assert_eq!(error_code(&rig.finish("o1", 20).await.2), ErrorCode::Unimplemented);
    rig.stop().await;
});
