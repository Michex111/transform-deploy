//! `ExecStart`: a command run inside a managed container, its input and output streamed through
//! the control plane. What it reads and writes is never stored, logged or redacted here: the
//! person at the other end has a shell in the container and can read its environment anyway.

use crate::{
    deploy::{container_name, find_ours, validate_app},
    dispatch::{message, Ctx},
    error::AgentError,
    pb::{agent_message::Payload as Out, command_result::Detail, log_chunk::Stream, *},
    Agent,
};
use futures::StreamExt;
use std::{
    sync::{
        atomic::{AtomicU64, Ordering},
        Arc,
    },
    time::{Duration, Instant},
};
use tokio::{io::AsyncWriteExt, sync::mpsc, time};

/// Sessions open on one app at once.
pub const MAX_PER_APP: usize = 4;
/// Output past this many bytes in one second is held back until the second is over, which makes the
/// container's own writes wait.
const OUTPUT_PER_SEC: usize = 1 << 20;
const CHUNK: usize = 32 * 1024;
const MAX_ARGS: usize = 64;
const MAX_ARG_LEN: usize = 4096;
/// Messages waiting for the command to read its input. More than this means it is not reading.
pub const INPUT_QUEUE: usize = 256;

/// What reaches a running exec from the control plane.
pub enum ExecIn {
    Data(Vec<u8>),
    Eof,
    Resize { cols: u16, rows: u16 },
}

/// One of an app's sessions; frees its place when dropped.
pub struct Slot {
    pub(crate) agent: Arc<Agent>,
    pub(crate) app: String,
}

impl Drop for Slot {
    fn drop(&mut self) {
        self.agent.release_exec(&self.app);
    }
}

fn size(v: u32, default: u16) -> u16 {
    match v {
        0 => default,
        n => n.min(u32::from(u16::MAX)) as u16,
    }
}

fn check_command(cmd: &[String]) -> Result<(), AgentError> {
    if cmd.len() > MAX_ARGS {
        return Err(AgentError::InvalidArgument(format!("a command has at most {MAX_ARGS} arguments")));
    }
    for a in cmd {
        if a.len() > MAX_ARG_LEN || a.contains('\0') {
            return Err(AgentError::InvalidArgument("an argument is too long or holds a NUL byte".into()));
        }
    }
    if cmd.first().is_some_and(String::is_empty) {
        return Err(AgentError::InvalidArgument("the command's first word is empty".into()));
    }
    Ok(())
}

pub async fn exec(ctx: &Ctx, req: ExecStart, mut input: mpsc::Receiver<ExecIn>) -> Result<CommandResult, AgentError> {
    if !ctx.agent.cfg.exec {
        return Err(AgentError::Unimplemented("exec"));
    }
    validate_app(&req.app)?;
    check_command(&req.command)?;
    let mut env = crate::isolation::exec_env(&req.env)?;
    let workdir = crate::isolation::workdir(&req.workdir)?;
    let name = container_name(&req.app);
    let found = find_ours(ctx, &name).await?.ok_or_else(|| AgentError::NotFound(name.clone()))?;
    if found.state != "running" {
        return Err(AgentError::InvalidArgument(format!("the container is {}, not running", found.state)));
    }
    let _slot = ctx.agent.take_exec(&req.app)?;

    let tty = req.tty;
    let cmd = if req.command.is_empty() { vec!["/bin/sh".to_string()] } else { req.command.clone() };
    if tty && !env.iter().any(|e| e.starts_with("TERM=")) {
        env.push("TERM=xterm-256color".to_string());
    }
    let docker = &ctx.agent.docker;
    let id = docker.exec_create(&name, cmd, tty, env, workdir).await?;
    let streams = docker.exec_start(&id, tty).await?;
    if tty {
        let _ = docker.exec_resize(&id, size(req.cols, 80), size(req.rows, 24)).await;
    }

    let started = Instant::now();
    let last = Arc::new(AtomicU64::new(0)); // millis since `started` of the last input or output
    let touch = {
        let last = last.clone();
        move || last.store(started.elapsed().as_millis() as u64, Ordering::Relaxed)
    };

    // Input is written on its own task: a command that is not reading must not stop its output being read.
    let writer = {
        let (agent, id, touch) = (ctx.agent.clone(), id.clone(), touch.clone());
        let mut stdin = streams.input;
        tokio::spawn(async move {
            while let Some(item) = input.recv().await {
                touch();
                match item {
                    ExecIn::Data(d) => {
                        if stdin.write_all(&d).await.is_err() || stdin.flush().await.is_err() {
                            break;
                        }
                    }
                    // A terminal has no "closed" input: the person types Ctrl-D, so that is what the end of input is.
                    // Closing the connection's write side would also end what the terminal prints.
                    ExecIn::Eof if tty => {
                        if stdin.write_all(&[4]).await.is_err() || stdin.flush().await.is_err() {
                            break;
                        }
                    }
                    ExecIn::Eof => {
                        let _ = stdin.shutdown().await;
                    }
                    ExecIn::Resize { cols, rows } => {
                        let _ = agent.docker.exec_resize(&id, cols, rows).await;
                    }
                }
            }
        })
    };

    let mut output = streams.output;
    let (idle, max) = (ctx.agent.cfg.exec_idle, ctx.agent.cfg.exec_max);
    let mut window = (Instant::now(), 0usize);
    let ended: Result<(), AgentError> = loop {
        let idle_at = started + Duration::from_millis(last.load(Ordering::Relaxed)) + idle;
        tokio::select! {
            () = ctx.cancel.cancelled() => break Err(AgentError::Cancelled),
            () = time::sleep_until(time::Instant::from_std(started + max)) => {
                break Err(AgentError::TimedOut(format!("the session reached its limit of {}", human(max))));
            }
            () = time::sleep_until(time::Instant::from_std(idle_at)) => {
                // The input task may have touched it while this sleep was set: only a real idle ends it.
                if Instant::now() >= started + Duration::from_millis(last.load(Ordering::Relaxed)) + idle {
                    break Err(AgentError::TimedOut(format!("nothing was typed or printed for {}", human(idle))));
                }
            }
            item = output.next() => match item {
                None => break Ok(()),
                Some(Err(_)) => break Ok(()), // the connection to the command ended; its status says why
                Some(Ok((is_stderr, bytes))) => {
                    touch();
                    for piece in bytes.chunks(CHUNK) {
                        let msg = ExecOutput { stream: if is_stderr { Stream::Stderr } else { Stream::Stdout } as i32, data: piece.to_vec() };
                        if ctx.tx.send(message(&ctx.request_id, Out::ExecOutput(msg))).await.is_err() {
                            break;
                        }
                    }
                    if window.0.elapsed() >= Duration::from_secs(1) {
                        window = (Instant::now(), 0);
                    }
                    window.1 += bytes.len();
                    if window.1 > OUTPUT_PER_SEC {
                        let wait_until = window.0 + Duration::from_secs(1);
                        tokio::select! {
                            () = time::sleep_until(time::Instant::from_std(wait_until)) => {}
                            () = ctx.cancel.cancelled() => break Err(AgentError::Cancelled),
                        }
                        window = (Instant::now(), 0);
                    }
                }
            }
        }
    };
    writer.abort();
    drop(output);

    if let Err(e) = ended {
        stop(ctx, &name, &id).await;
        return Err(e);
    }
    // The output ended: the command did. Docker needs a moment to record how.
    let mut code = -1i64;
    for _ in 0..50 {
        match docker.exec_inspect(&id).await {
            Ok((false, Some(c), _)) => {
                code = c;
                break;
            }
            Ok(_) => time::sleep(Duration::from_millis(100)).await,
            Err(_) => break,
        }
    }
    let code = i32::try_from(code).unwrap_or(-1);
    Ok(CommandResult { summary: format!("exited with status {code}"), detail: Some(Detail::Exec(ExecResult { exit_code: code })) })
}

/// Ends a command that is still running. Closing its connection already hangs up a terminal; this also
/// reaches one without a terminal, by asking the container's own `kill` for its process.
async fn stop(ctx: &Ctx, container: &str, exec_id: &str) {
    let Ok((true, _, host_pid)) = ctx.agent.docker.exec_inspect(exec_id).await else { return };
    let Some(pid) = container_pid(host_pid) else { return };
    let kill = vec!["/bin/sh".to_string(), "-c".to_string(), format!("kill -KILL {pid}")];
    let _ = time::timeout(Duration::from_secs(5), ctx.agent.docker.exec_quiet(container, kill)).await;
}

/// The pid a process has inside its own pid namespace, from `NSpid` in its status on the host.
fn container_pid(host_pid: i64) -> Option<u64> {
    if host_pid <= 0 {
        return None;
    }
    let status = std::fs::read_to_string(format!("/proc/{host_pid}/status")).ok()?;
    let line = status.lines().find(|l| l.starts_with("NSpid:"))?;
    line.split_whitespace().last()?.parse().ok()
}

fn human(d: Duration) -> String {
    let s = d.as_secs();
    match s {
        s if s >= 3600 && s % 3600 == 0 => format!("{} h", s / 3600),
        s if s >= 60 && s % 60 == 0 => format!("{} min", s / 60),
        s => format!("{s} s"),
    }
}
