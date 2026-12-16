//! The shipped example config and the config rules, exercised through the real binary.

use std::{
    io::Read,
    path::PathBuf,
    process::{Child, Command, Stdio},
    time::{Duration, Instant},
};

const BIN: &str = env!("CARGO_BIN_EXE_transform-agent");

fn example() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("deploy/config.example.toml")
}

/// Kills the child on drop so a failed assertion cannot leak a process.
struct Agent(Child);
impl Drop for Agent {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

fn spawn(args: &[&str]) -> Agent {
    let child = Command::new(BIN)
        .args(args)
        // Isolate from the developer's environment.
        .env_remove("AGENT_CONFIG")
        .env_remove("AGENT_CONTROL_PLANE_URL")
        .env_remove("AGENT_INSECURE")
        .env("NO_COLOR", "1")
        .env("RUST_LOG", "info")
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    Agent(child)
}

/// Waits up to `secs` for the process to exit; `None` if it is still running.
fn exit_within(agent: &mut Agent, secs: u64) -> Option<std::process::ExitStatus> {
    let end = Instant::now() + Duration::from_secs(secs);
    while Instant::now() < end {
        if let Some(status) = agent.0.try_wait().unwrap() {
            return Some(status);
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    None
}

fn output(agent: &mut Agent) -> String {
    let mut text = String::new();
    if let Some(mut s) = agent.0.stderr.take() {
        s.read_to_string(&mut text).ok();
    }
    if let Some(mut s) = agent.0.stdout.take() {
        s.read_to_string(&mut text).ok();
    }
    text
}

/// A scratch state directory, so tests never need /var/lib to be writable.
fn state_dir(tag: &str) -> String {
    std::env::temp_dir().join(format!("transform-agent-cfgtest-{tag}-{}", std::process::id())).to_string_lossy().into_owned()
}

fn temp_config(tag: &str, body: &str) -> PathBuf {
    let p = std::env::temp_dir().join(format!("transform-agent-cfg-{tag}-{}.toml", std::process::id()));
    std::fs::write(&p, body).unwrap();
    p
}

#[test]
fn the_shipped_example_config_is_accepted() {
    let cfg = example();
    // --insecure only lifts the requirement that the example's cert files exist.
    let state = state_dir("example");
    let mut agent = spawn(&["--config", cfg.to_str().unwrap(), "--insecure", "--state-dir", &state]);
    assert!(exit_within(&mut agent, 2).is_none(), "agent exited on the example config: {}", output(&mut agent));
    std::fs::remove_dir_all(state).ok();
}

#[test]
fn an_unknown_key_is_an_error_not_a_silent_default() {
    let cfg = temp_config("typo", "contorl_plane_url = \"https://x:1\"\n");
    let mut agent = spawn(&["--config", cfg.to_str().unwrap(), "--insecure"]);
    let status = exit_within(&mut agent, 10).expect("agent should refuse to start");
    assert!(!status.success());
    let out = output(&mut agent);
    assert!(out.contains("unknown field") && out.contains("contorl_plane_url"), "{out}");
    std::fs::remove_file(cfg).ok();
}

#[test]
fn a_control_plane_url_is_required() {
    let mut agent = spawn(&["--insecure"]);
    let status = exit_within(&mut agent, 10).expect("agent should refuse to start");
    assert!(!status.success());
    assert!(output(&mut agent).contains("control_plane_url is required"));
}

#[test]
fn tls_is_required_unless_insecure() {
    let mut agent = spawn(&["--control-plane-url", "https://x:1"]);
    let status = exit_within(&mut agent, 10).expect("agent should refuse to start");
    assert!(!status.success());
    assert!(output(&mut agent).contains("mTLS requires tls_cert, tls_key and tls_ca"));

    // Partial TLS settings are no better than none.
    let mut agent = spawn(&["--control-plane-url", "https://x:1", "--tls-cert", "/nope/a.pem"]);
    assert!(!exit_within(&mut agent, 10).expect("should refuse").success());
}

#[test]
fn flags_override_the_file() {
    let cfg = temp_config("override", "control_plane_url = \"http://127.0.0.1:1\"\nheartbeat_secs = 1\n");
    // The flag wins, so the agent dials a port we can see it failing against.
    let state = state_dir("override");
    let mut agent = spawn(&["--config", cfg.to_str().unwrap(), "--insecure", "--control-plane-url", "http://127.0.0.1:2", "--state-dir", &state]);
    std::thread::sleep(Duration::from_millis(1500));
    assert!(exit_within(&mut agent, 0).is_none(), "agent should keep retrying");
    agent.0.kill().unwrap();
    agent.0.wait().unwrap();
    let out = output(&mut agent);
    assert!(out.contains("session failed"), "{out}");
    std::fs::remove_file(cfg).ok();
    std::fs::remove_dir_all(state).ok();
}

#[test]
fn an_unusable_state_dir_is_named_in_the_error() {
    let mut agent = spawn(&["--insecure", "--control-plane-url", "http://127.0.0.1:1", "--state-dir", "/proc/transform-agent-nope/state"]);
    let status = exit_within(&mut agent, 10).expect("agent should refuse to start");
    assert!(!status.success());
    let out = output(&mut agent);
    assert!(out.contains("cannot create state directory /proc/transform-agent-nope/state"), "{out}");
}
