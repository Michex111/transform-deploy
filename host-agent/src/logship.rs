//! Ships what managed containers write to the control plane, so history outlives the container and
//! can be searched.
//!
//! One shipper follows each running container's logs from where the last one stopped (a cursor per
//! app in `state.json`), masks secret values, and sends batches of lines. It is best effort by
//! design: batches go out with `try_send`, so a full queue costs lines (counted in `dropped`) and
//! never holds up a command, and an app that writes more than the per-second cap loses the excess
//! the same way. What the control plane receives is never replayed from here: a batch that was
//! accepted by the outbound queue counts as shipped.

use crate::{
    dispatch::{message, Outbound},
    pb::{agent_message::Payload as Out, log_chunk::Stream, LogBatch, LogRecord},
    redact::Redactor,
    Agent,
};
use futures::StreamExt;
use std::{
    collections::HashMap,
    sync::Arc,
    time::{Duration, Instant},
};
use tokio::{sync::mpsc::error::TrySendError, task::JoinHandle, time};
use tokio_util::sync::CancellationToken;

/// A line is cut to this many bytes, after masking, so a secret is never cut in half and left unmasked.
pub const MAX_LINE: usize = 4096;
const FLUSH_BYTES: usize = 64 * 1024;
const FLUSH_EVERY: Duration = Duration::from_secs(1);
const SCAN_EVERY: Duration = Duration::from_secs(2);
/// What a first attach reads of a container that has no cursor yet.
const FIRST_TAIL: u32 = 2000;

// ------------------------------------------------------------ pure parts

/// Days since 1970-01-01 of a civil date (proleptic Gregorian).
fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (if m > 2 { m - 3 } else { m + 9 }) + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

/// Parses `2026-01-02T03:04:05.123456789Z` (Docker's stamp; the fraction may be shorter or absent).
pub fn parse_stamp(s: &str) -> Option<i64> {
    let b = s.as_bytes();
    if b.len() < 20 || b[4] != b'-' || b[7] != b'-' || b[10] != b'T' || b[13] != b':' || b[16] != b':' {
        return None;
    }
    let num = |from: usize, to: usize| -> Option<i64> {
        let part = s.get(from..to)?;
        part.bytes().all(|c| c.is_ascii_digit()).then(|| part.parse().ok()).flatten()
    };
    let (y, mo, d, h, mi, sec) = (num(0, 4)?, num(5, 7)?, num(8, 10)?, num(11, 13)?, num(14, 16)?, num(17, 19)?);
    if !(1..=12).contains(&mo) || !(1..=31).contains(&d) || h > 23 || mi > 59 || sec > 60 {
        return None;
    }
    let mut rest = &s[19..];
    let mut frac = 0i64;
    if let Some(r) = rest.strip_prefix('.') {
        let digits: String = r.chars().take_while(char::is_ascii_digit).collect();
        if digits.is_empty() {
            return None;
        }
        rest = &r[digits.len()..];
        let mut nine = digits.chars().take(9).collect::<String>();
        while nine.len() < 9 {
            nine.push('0');
        }
        frac = nine.parse().ok()?;
    }
    if rest != "Z" {
        return None;
    }
    let secs = days_from_civil(y, mo, d) * 86_400 + h * 3600 + mi * 60 + sec;
    secs.checked_mul(1_000_000_000)?.checked_add(frac)
}

/// One Docker record (`<stamp> <text>`, as the frame arrived) as `(time, lines)`. A record is normally
/// one line; any further lines in it share its time.
pub fn split_record(frame: &[u8]) -> Option<(i64, Vec<Vec<u8>>)> {
    let text = std::str::from_utf8(&frame[..frame.iter().position(|&b| b == b' ').unwrap_or(frame.len())]).ok()?;
    let ts = parse_stamp(text)?;
    let body = frame.get(text.len() + 1..).unwrap_or(&[]);
    let mut lines: Vec<Vec<u8>> = body.split(|&b| b == b'\n').map(|l| l.strip_suffix(b"\r").unwrap_or(l).to_vec()).collect();
    if lines.last().is_some_and(Vec::is_empty) {
        lines.pop();
    }
    if lines.is_empty() {
        lines.push(Vec::new());
    }
    Some((ts, lines))
}

/// Masks, then makes the line text the control plane can store: valid UTF-8, no NULs, at most `MAX_LINE` bytes.
pub fn finish_line(redactor: &Redactor, raw: &[u8]) -> String {
    let masked = redactor.redact_all(raw);
    let mut text = String::from_utf8_lossy(&masked).replace('\0', "");
    if text.len() > MAX_LINE {
        let mut cut = MAX_LINE;
        while !text.is_char_boundary(cut) {
            cut -= 1;
        }
        text.truncate(cut);
    }
    text
}

/// At most `per_sec` lines in any one second; the rest are counted.
pub struct Cap {
    per_sec: u32,
    window: u64,
    used: u32,
    pub dropped: u32,
}

impl Cap {
    pub fn new(per_sec: u32) -> Self {
        Self { per_sec, window: u64::MAX, used: 0, dropped: 0 }
    }

    /// `secs` is any steadily increasing clock in whole seconds.
    pub fn admit(&mut self, secs: u64) -> bool {
        if secs != self.window {
            self.window = secs;
            self.used = 0;
        }
        if self.used >= self.per_sec {
            self.dropped = self.dropped.saturating_add(1);
            return false;
        }
        self.used += 1;
        true
    }
}

// ------------------------------------------------------------ shipping

struct Pending {
    records: Vec<LogRecord>,
    bytes: usize,
    last_ts: i64,
}

async fn ship(agent: Arc<Agent>, tx: Outbound, app: String, container: String, cancel: CancellationToken) {
    // What to mask comes from the container itself, so that a container that is still being deployed
    // (its secrets not yet recorded anywhere else) is never shipped unmasked.
    let secrets = match agent.docker.secret_values(&container).await {
        Ok(Some(values)) => values,
        Ok(None) => {
            // Made by an agent that did not label its containers: the saved record is all there is, and
            // without one the deploy is not finished, so wait.
            if agent.known_secrets(&app).is_none() && agent.state.get(&app).await.is_none() {
                return;
            }
            match crate::logs::secrets_for(&agent, &app, &container).await {
                Ok(s) => s,
                Err(e) => {
                    tracing::warn!(app = %app, error = %e, "not shipping logs: secrets are unknown");
                    return;
                }
            }
        }
        Err(e) => {
            // Shipping without knowing the secrets could leak them; try again at the next scan.
            tracing::warn!(app = %app, error = %e, "not shipping logs: secrets are unknown");
            return;
        }
    };
    let redactor = Redactor::for_lines(&secrets);
    let cursor = agent.state.log_cursor(&app).await;
    let (since, tail) = match cursor {
        Some(c) => (c, 0),
        None => (0, FIRST_TAIL),
    };
    let started = Instant::now();
    let mut cap = Cap::new(agent.cfg.log_lines_per_sec);
    let mut stream = std::pin::pin!(agent.docker.logs_stamped(&container, true, tail, since));
    let mut pending = Pending { records: Vec::new(), bytes: 0, last_ts: cursor.unwrap_or(0) };
    let mut tick = time::interval(FLUSH_EVERY);
    tick.set_missed_tick_behavior(time::MissedTickBehavior::Delay);
    let mut dropped_queue: u32 = 0;
    let mut lines_since_flush = 0usize;
    loop {
        tokio::select! {
            _ = cancel.cancelled() => return,
            _ = tick.tick() => {
                flush(&agent, &tx, &app, &container, &mut pending, &mut cap, &mut dropped_queue).await;
                lines_since_flush = 0;
            }
            item = stream.next() => match item {
                None => break,
                Some(Err(e)) => {
                    tracing::debug!(app = %app, error = %e, "log follow ended");
                    break;
                }
                Some(Ok((is_stderr, frame))) => {
                    let Some((ts, lines)) = split_record(&frame) else { continue };
                    if cursor.is_some_and(|c| ts <= c) {
                        continue; // already shipped: Docker's `since` is only whole seconds
                    }
                    for line in lines {
                        if !cap.admit(started.elapsed().as_secs()) {
                            continue;
                        }
                        let text = finish_line(&redactor, &line);
                        pending.bytes += text.len() + 16;
                        pending.records.push(LogRecord {
                            stream: if is_stderr { Stream::Stderr } else { Stream::Stdout } as i32,
                            ts_unix_nanos: ts,
                            line: text,
                        });
                        lines_since_flush += 1;
                    }
                    pending.last_ts = pending.last_ts.max(ts);
                    if pending.bytes >= FLUSH_BYTES || lines_since_flush >= 1000 {
                        flush(&agent, &tx, &app, &container, &mut pending, &mut cap, &mut dropped_queue).await;
                        lines_since_flush = 0;
                    }
                }
            }
        }
    }
    flush(&agent, &tx, &app, &container, &mut pending, &mut cap, &mut dropped_queue).await;
}

async fn flush(agent: &Agent, tx: &Outbound, app: &str, container: &str, p: &mut Pending, cap: &mut Cap, dropped_queue: &mut u32) {
    let dropped = cap.dropped.saturating_add(*dropped_queue);
    if p.records.is_empty() && dropped == 0 {
        return;
    }
    let records = std::mem::take(&mut p.records);
    p.bytes = 0;
    let count = records.len() as u32;
    let batch = LogBatch { app: app.to_string(), container_id: container.to_string(), records, dropped };
    match tx.try_send(message("", Out::LogBatch(batch))) {
        Ok(()) => {
            cap.dropped = 0;
            *dropped_queue = 0;
        }
        Err(TrySendError::Full(_)) => {
            // Lost, and said so in the next batch. The cursor still moves: the container's own log
            // is the only copy and a retry would reorder lines.
            *dropped_queue = dropped_queue.saturating_add(count);
        }
        Err(TrySendError::Closed(_)) => return,
    }
    if p.last_ts > 0 {
        if let Err(e) = agent.state.set_log_cursor(app, p.last_ts).await {
            tracing::warn!(app = %app, error = %e, "could not save the log cursor");
        }
    }
}

/// Follows every managed, running container until `cancel`.
pub async fn run(agent: Arc<Agent>, tx: Outbound, cancel: CancellationToken) {
    if agent.cfg.log_lines_per_sec == 0 {
        return;
    }
    let mut shippers: HashMap<String, (CancellationToken, JoinHandle<()>)> = HashMap::new(); // by container id
    let mut tick = time::interval(SCAN_EVERY);
    tick.set_missed_tick_behavior(time::MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            _ = cancel.cancelled() => break,
            _ = tick.tick() => {}
        }
        shippers.retain(|_, (_, h)| !h.is_finished());
        let list = match agent.docker.list_managed().await {
            Ok(l) => l,
            Err(e) => {
                tracing::debug!(error = %e, "no log shipping scan this round");
                continue;
            }
        };
        for c in list.iter().filter(|c| c.state == "running") {
            if shippers.contains_key(&c.id) {
                continue;
            }
            let token = cancel.child_token();
            let handle = tokio::spawn(ship(agent.clone(), tx.clone(), c.app.clone(), c.id.clone(), token.clone()));
            shippers.insert(c.id.clone(), (token, handle));
        }
        // A container that is gone has a finished follow; one that stopped is picked up again if it restarts.
    }
    for (token, _) in shippers.values() {
        token.cancel();
    }
}
