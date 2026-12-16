//! `StreamLogs`: container logs to the control plane, secrets masked, batched.

use crate::{
    deploy::{container_name, find_ours, validate_app},
    dispatch::{message, Ctx},
    error::AgentError,
    pb::{agent_message::Payload as Out, log_chunk::Stream, *},
    redact::Redactor,
    Agent,
};
use futures::StreamExt;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tokio::time;

const FLUSH_BYTES: usize = 64 * 1024;
const FLUSH_EVERY: Duration = Duration::from_millis(200);

/// Secret values to mask for `app`. Deploys remember them in memory; after an
/// agent restart they are rebuilt from the saved key names plus the running
/// container's environment.
pub async fn secrets_for(agent: &Agent, app: &str, container: &str) -> Result<Vec<String>, AgentError> {
    if let Some(known) = agent.known_secrets(app) {
        return Ok(known);
    }
    let keys = agent.state.get(app).await.map(|r| r.secret_keys).unwrap_or_default();
    if keys.is_empty() {
        return Ok(Vec::new());
    }
    let env = agent.docker.env(container).await?;
    let values: Vec<String> = keys.iter().filter_map(|k| env.get(k).cloned()).collect();
    agent.remember_secrets(app, values.clone());
    Ok(values)
}

/// One output stream (stdout or stderr) with its own redaction state and a
/// pending batch.
struct Lane {
    stream: Stream,
    redactor: Redactor,
    batch: Vec<u8>,
    batch_ts: i64,
}

impl Lane {
    fn new(stream: Stream, secrets: &[String]) -> Self {
        Self { stream, redactor: Redactor::new(secrets), batch: Vec::new(), batch_ts: 0 }
    }

    fn add(&mut self, bytes: Vec<u8>) {
        if bytes.is_empty() {
            return;
        }
        if self.batch.is_empty() {
            self.batch_ts = now_nanos();
        }
        self.batch.extend(bytes);
    }

    fn take(&mut self) -> Option<LogChunk> {
        (!self.batch.is_empty()).then(|| LogChunk {
            stream: self.stream as i32,
            data: std::mem::take(&mut self.batch),
            ts_unix_nanos: self.batch_ts,
        })
    }
}

fn now_nanos() -> i64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_nanos() as i64).unwrap_or(0)
}

pub async fn stream_logs(ctx: &Ctx, req: StreamLogs) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let name = container_name(&req.app);
    find_ours(ctx, &name).await?.ok_or_else(|| AgentError::NotFound(name.clone()))?;
    let secrets = secrets_for(&ctx.agent, &req.app, &name).await?;

    let mut lanes = [Lane::new(Stream::Stdout, &secrets), Lane::new(Stream::Stderr, &secrets)];
    let mut logs = std::pin::pin!(ctx.agent.docker.logs(&name, req.follow, req.tail, req.since_unix));
    let mut tick = time::interval(FLUSH_EVERY);
    tick.set_missed_tick_behavior(time::MissedTickBehavior::Delay);
    let mut sent_bytes: u64 = 0;

    let ended: Result<(), AgentError> = loop {
        tokio::select! {
            _ = ctx.cancel.cancelled() => break Err(AgentError::Cancelled),
            _ = tick.tick() => {
                for lane in &mut lanes {
                    if let Some(chunk) = lane.take() {
                        sent_bytes += chunk.data.len() as u64;
                        if !send(ctx, chunk).await { return Err(AgentError::Cancelled); }
                    }
                }
            }
            item = logs.next() => match item {
                None => break Ok(()),
                Some(Err(e)) => break Err(e.into()),
                Some(Ok((is_stderr, bytes))) => {
                    let lane = &mut lanes[usize::from(is_stderr)];
                    let safe = lane.redactor.push(&bytes);
                    lane.add(safe);
                    if lane.batch.len() >= FLUSH_BYTES {
                        if let Some(chunk) = lane.take() {
                            sent_bytes += chunk.data.len() as u64;
                            if !send(ctx, chunk).await { return Err(AgentError::Cancelled); }
                        }
                    }
                }
            }
        }
    };

    // Natural end of stream: release anything the redactor was holding back.
    // On cancel or error the held bytes are dropped rather than risk sending
    // part of a secret.
    if ended.is_ok() {
        for lane in &mut lanes {
            let rest = lane.redactor.finish();
            lane.add(rest);
            if let Some(chunk) = lane.take() {
                sent_bytes += chunk.data.len() as u64;
                send(ctx, chunk).await;
            }
        }
    }
    ended?;
    Ok(CommandResult { summary: format!("log stream ended after {sent_bytes} bytes"), detail: None })
}

/// `false` means the session is gone and there is nobody to stream to.
async fn send(ctx: &Ctx, chunk: LogChunk) -> bool {
    ctx.tx.send(message(&ctx.request_id, Out::LogChunk(chunk))).await.is_ok()
}
