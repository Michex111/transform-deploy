//! Container commands: deploy, stop, status.
//!
//! A deploy swaps containers in place: the old one is stopped and held aside as
//! `<name>-PREV`, the new one must pass its health check, and on any failure or
//! cancel the old one is put back.

use crate::{
    dispatch::Ctx,
    docker::{Container, DeploySpec, LABEL_APP, LABEL_DEPLOY_ID, LABEL_MANAGED, PREV_SUFFIX},
    error::AgentError,
    pb::{command_result::Detail, *},
    redact::Redactor,
    state::AppRecord,
};
use base64::Engine as _;
use bollard::auth::DockerCredentials;
use std::{
    collections::HashMap,
    time::{Duration, Instant},
};

/// Docker name for an app's container.
pub fn container_name(app: &str) -> String {
    format!("transform-{app}")
}

/// Lowercase letters, digits, `_`, `.`, `-`; must start alphanumeric. Keeps
/// app names safe to embed in a container name.
pub fn validate_app(app: &str) -> Result<(), AgentError> {
    let ok = !app.is_empty()
        && app.len() <= 63
        && app.starts_with(|c: char| c.is_ascii_lowercase() || c.is_ascii_digit())
        && app.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || matches!(c, '_' | '.' | '-'));
    if ok {
        Ok(())
    } else {
        Err(AgentError::InvalidArgument(format!(
            "app {app:?} must be 1-63 chars of a-z, 0-9, '_', '.', '-' and start with a letter or digit"
        )))
    }
}

fn port(n: u32, what: &str) -> Result<u16, AgentError> {
    match u16::try_from(n) {
        Ok(p) if p != 0 => Ok(p),
        _ => Err(AgentError::InvalidArgument(format!("{what} {n} is not a valid port"))),
    }
}

fn parse_ports(ports: &[PortMapping]) -> Result<Vec<(u16, u16)>, AgentError> {
    ports
        .iter()
        .map(|p| Ok((port(p.host_port, "host_port")?, port(p.container_port, "container_port")?)))
        .collect()
}

fn parse_registry_auth(b64: &str) -> Result<Option<DockerCredentials>, AgentError> {
    if b64.is_empty() {
        return Ok(None);
    }
    let bytes = base64::engine::general_purpose::STANDARD
        .decode(b64)
        .map_err(|_| AgentError::InvalidArgument("registry_auth is not valid base64".into()))?;
    let creds = serde_json::from_slice(&bytes)
        .map_err(|_| AgentError::InvalidArgument("registry_auth is not valid credentials JSON".into()))?;
    Ok(Some(creds))
}

/// Refuses to act on a container with our name that we did not create.
/// Returns the container if it exists and is ours, `None` if it does not exist.
pub(crate) async fn find_ours(ctx: &Ctx, name: &str) -> Result<Option<Container>, AgentError> {
    match ctx.agent.docker.status(name).await? {
        Some(c) if !c.managed => Err(AgentError::AlreadyExists(format!(
            "container {name} exists but is not managed by this agent; refusing to touch it"
        ))),
        found => Ok(found),
    }
}

pub fn prev_name(name: &str) -> String {
    format!("{name}{PREV_SUFFIX}")
}

const DEFAULT_TIMEOUT_SECS: u64 = 60;
const DEFAULT_INTERVAL_SECS: u64 = 2;
/// With no health check configured, the container must still be running after this.
const SETTLE: Duration = Duration::from_secs(5);

pub async fn deploy_container(ctx: &Ctx, req: DeployContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    if req.image.is_empty() {
        return Err(AgentError::InvalidArgument("image is required".into()));
    }
    let ports = parse_ports(&req.ports)?;
    let creds = parse_registry_auth(&req.registry_auth)?;
    let health = HealthPlan::from_request(req.health.as_ref(), &ports)?;
    let agent = &ctx.agent;
    let _guard = agent.lock_app(&req.app).await;

    let name = container_name(&req.app);
    let prev = prev_name(&name);
    find_ours(ctx, &name).await?; // fail before pulling anything

    // Pulling changes nothing on the host yet, so cancelling here is free.
    ctx.progress("pulling", &req.image).await;
    tokio::select! {
        _ = ctx.cancel.cancelled() => return Err(AgentError::Cancelled),
        r = agent.docker.pull(&req.image, creds) => r?,
    }

    recover_stale_prev(ctx, &name, &prev).await?;

    // Point of no return: from here every failure path restores the old container.
    ctx.progress("starting", &name).await;
    let had_old = hold_old_aside(ctx, &name, &prev).await?;
    let labels = HashMap::from([
        (LABEL_MANAGED.to_string(), "true".to_string()),
        (LABEL_APP.to_string(), req.app.clone()),
        (LABEL_DEPLOY_ID.to_string(), ctx.request_id.clone()),
    ]);
    let started = agent
        .docker
        .create_and_start(DeploySpec {
            name: name.clone(),
            image: req.image.clone(),
            env: req.env.clone(),
            ports: ports.clone(),
            labels,
        })
        .await;

    let outcome = match started {
        Ok(id) => {
            ctx.progress("health_check", &health.describe()).await;
            match wait_healthy(ctx, &name, &health).await {
                Ok(()) => Ok(id),
                Err(reason) => Err(reason),
            }
        }
        Err(e) => Err(Failure::Error(e.into())),
    };

    match outcome {
        Ok(container_id) => {
            if had_old {
                if let Err(e) = agent.docker.remove_if_exists(&prev).await {
                    tracing::warn!(app = %req.app, error = %e, "could not remove previous container");
                }
            }
            agent.remember_secrets(&req.app, secret_values(&req.env, &req.secret_keys));
            let record = AppRecord::new(container_id.clone(), req.image.clone(), &req.env, &req.secret_keys, ports, ctx.request_id.clone());
            if let Err(e) = agent.state.upsert(&req.app, record).await {
                // The container is up; losing the record only costs reconciliation detail.
                tracing::error!(app = %req.app, error = %e, "failed to save state");
            }
            Ok(CommandResult {
                summary: format!("deployed {} as {name}", req.image),
                detail: Some(Detail::Deploy(DeployResult { container_id, image: req.image })),
            })
        }
        Err(failure) => {
            // Capture logs before the failed container is removed.
            let logs = match &failure {
                Failure::Unhealthy(_) => mask_secrets(
                    &agent.docker.tail_logs(&name, 50).await.unwrap_or_default(),
                    &req.env,
                    &req.secret_keys,
                ),
                _ => String::new(),
            };
            ctx.progress("rolling_back", if had_old { "restoring previous container" } else { "removing failed container" }).await;
            let rolled = roll_back(ctx, &name, &prev, had_old).await;
            Err(failure.into_error(logs, had_old, rolled))
        }
    }
}

/// How a deploy attempt failed after the point of no return.
enum Failure {
    Unhealthy(String),
    Cancelled,
    Error(AgentError),
}

impl Failure {
    fn into_error(self, logs: String, had_old: bool, rolled_back: Result<(), String>) -> AgentError {
        let outcome = match (&rolled_back, had_old) {
            (Err(e), _) => format!("ROLLBACK FAILED: {e}"),
            (Ok(()), true) => "rolled back to the previous container".to_string(),
            (Ok(()), false) => "no previous container to restore".to_string(),
        };
        if let Err(e) = &rolled_back {
            tracing::error!(error = %e, "rollback failed");
        }
        match self {
            Failure::Unhealthy(reason) => AgentError::HealthCheckFailed { message: format!("{reason}; {outcome}"), detail: logs },
            Failure::Cancelled => AgentError::Cancelled,
            Failure::Error(e) if rolled_back.is_err() => AgentError::Internal(format!("{e}; {outcome}")),
            Failure::Error(e) => e,
        }
    }
}

/// An earlier agent run may have died mid-deploy, leaving the old container
/// held aside. Put things back before starting a new deploy.
async fn recover_stale_prev(ctx: &Ctx, name: &str, prev: &str) -> Result<(), AgentError> {
    let docker = &ctx.agent.docker;
    if docker.status(prev).await?.is_none() {
        return Ok(());
    }
    if docker.status(name).await?.is_some() {
        // Both exist: the newer one was never confirmed healthy and the deploy
        // is being redone anyway, so drop the stale holder.
        tracing::warn!(%name, "removing stale held-aside container");
        docker.remove_if_exists(prev).await?;
    } else {
        tracing::warn!(%name, "restoring container left aside by an interrupted deploy");
        docker.rename(prev, name).await?;
        docker.start(name).await?;
    }
    Ok(())
}

/// Stops the running container (if any) and renames it out of the way.
async fn hold_old_aside(ctx: &Ctx, name: &str, prev: &str) -> Result<bool, AgentError> {
    let docker = &ctx.agent.docker;
    if docker.status(name).await?.is_none() {
        return Ok(false);
    }
    // The old container must stop first: it holds the host ports the new one
    // needs, so a short outage is unavoidable.
    docker.stop(name, false).await?;
    docker.rename(name, prev).await?;
    Ok(true)
}

/// Removes the failed container and brings the old one back. Runs even when the
/// command was cancelled, so it must not look at the cancel token.
async fn roll_back(ctx: &Ctx, name: &str, prev: &str, had_old: bool) -> Result<(), String> {
    let docker = &ctx.agent.docker;
    docker.remove_if_exists(name).await.map_err(|e| format!("removing failed container: {e}"))?;
    if had_old {
        docker.rename(prev, name).await.map_err(|e| format!("restoring name: {e}"))?;
        docker.start(name).await.map_err(|e| format!("restarting previous container: {e}"))?;
    }
    Ok(())
}

// ------------------------------------------------------------------ health

#[derive(Debug, PartialEq)]
enum Probe {
    /// Still running after `SETTLE`.
    Settle,
    Http { port: u16, path: String, expect_status: u16 },
    Tcp { port: u16 },
    DockerHealth,
}

#[derive(Debug, PartialEq)]
struct HealthPlan {
    probe: Probe,
    timeout: Duration,
    interval: Duration,
}

impl HealthPlan {
    fn from_request(h: Option<&HealthCheck>, ports: &[(u16, u16)]) -> Result<Self, AgentError> {
        let Some(h) = h else {
            return Ok(Self { probe: Probe::Settle, timeout: SETTLE, interval: Duration::from_secs(1) });
        };
        let probe = match &h.check {
            None => Probe::Settle,
            Some(health_check::Check::Http(c)) => {
                let path = if c.path.is_empty() { "/".to_string() } else { c.path.clone() };
                if !path.starts_with('/') {
                    return Err(AgentError::InvalidArgument("health http path must start with '/'".into()));
                }
                let expect_status = u16::try_from(c.expect_status)
                    .ok()
                    .filter(|s| *s == 0 || (100..600).contains(s))
                    .ok_or_else(|| AgentError::InvalidArgument("health expect_status is not an HTTP status".into()))?;
                Probe::Http { port: host_port(c.port, ports)?, path, expect_status }
            }
            Some(health_check::Check::Tcp(c)) => Probe::Tcp { port: host_port(c.port, ports)? },
            Some(health_check::Check::Docker(_)) => Probe::DockerHealth,
        };
        let secs = |v: u32, default: u64| Duration::from_secs(if v == 0 { default } else { u64::from(v) });
        Ok(Self {
            timeout: if matches!(probe, Probe::Settle) { SETTLE } else { secs(h.timeout_secs, DEFAULT_TIMEOUT_SECS) },
            interval: secs(h.interval_secs, DEFAULT_INTERVAL_SECS),
            probe,
        })
    }

    fn describe(&self) -> String {
        match &self.probe {
            Probe::Settle => format!("running for {}s", SETTLE.as_secs()),
            Probe::Http { port, path, .. } => format!("http :{port}{path}"),
            Probe::Tcp { port } => format!("tcp :{port}"),
            Probe::DockerHealth => "docker healthcheck".to_string(),
        }
    }
}

/// A health port of 0 means "the first mapped host port".
fn host_port(port: u32, ports: &[(u16, u16)]) -> Result<u16, AgentError> {
    if port == 0 {
        return ports
            .first()
            .map(|(h, _)| *h)
            .ok_or_else(|| AgentError::InvalidArgument("health check needs a port, and the deploy maps none".into()));
    }
    self::port(port, "health port")
}

/// 0 means any 2xx.
fn status_matches(expect: u16, got: u16) -> bool {
    if expect == 0 {
        (200..300).contains(&got)
    } else {
        expect == got
    }
}

/// Polls until the probe passes, the budget runs out, the container dies, or
/// the command is cancelled.
async fn wait_healthy(ctx: &Ctx, name: &str, plan: &HealthPlan) -> Result<(), Failure> {
    let docker = &ctx.agent.docker;
    let http = reqwest::Client::builder()
        .timeout(Duration::from_secs(3))
        .redirect(reqwest::redirect::Policy::none())
        .build()
        .map_err(|e| Failure::Error(AgentError::Internal(e.to_string())))?;
    let deadline = Instant::now() + plan.timeout;
    let mut last = String::from("no attempt completed");
    loop {
        // A dead container will never become healthy; fail fast.
        match docker.status(name).await {
            Ok(Some(c)) if c.state == "running" => {}
            Ok(Some(c)) => return Err(Failure::Unhealthy(format!("container is {} instead of running", c.state))),
            Ok(None) => return Err(Failure::Unhealthy("container disappeared".into())),
            Err(e) => return Err(Failure::Error(e.into())),
        }

        match &plan.probe {
            // The status check above is the probe: running now, and we got
            // through the whole window.
            Probe::Settle => {
                if Instant::now() >= deadline {
                    return Ok(());
                }
            }
            Probe::Http { port, path, expect_status } => {
                match http.get(format!("http://127.0.0.1:{port}{path}")).send().await {
                    Ok(r) if status_matches(*expect_status, r.status().as_u16()) => return Ok(()),
                    Ok(r) => last = format!("GET {path} returned {}", r.status().as_u16()),
                    Err(e) => last = format!("GET {path} failed: {}", e.without_url()),
                }
            }
            Probe::Tcp { port } => {
                match tokio::time::timeout(Duration::from_secs(3), tokio::net::TcpStream::connect(("127.0.0.1", *port))).await {
                    Ok(Ok(_)) => return Ok(()),
                    Ok(Err(e)) => last = format!("tcp :{port} failed: {e}"),
                    Err(_) => last = format!("tcp :{port} timed out"),
                }
            }
            Probe::DockerHealth => match docker.health_status(name).await {
                Ok(Some(s)) if s == "healthy" => return Ok(()),
                Ok(Some(s)) => last = format!("docker health is {s}"),
                Ok(None) => return Err(Failure::Unhealthy("image defines no HEALTHCHECK".into())),
                Err(e) => return Err(Failure::Error(e.into())),
            },
        }

        let pause = if matches!(plan.probe, Probe::Settle) {
            plan.interval.min(deadline.saturating_duration_since(Instant::now()))
        } else if Instant::now() + plan.interval > deadline {
            return Err(Failure::Unhealthy(format!("not healthy after {}s: {last}", plan.timeout.as_secs())));
        } else {
            plan.interval
        };
        tokio::select! {
            _ = ctx.cancel.cancelled() => return Err(Failure::Cancelled),
            _ = tokio::time::sleep(pause) => {}
        }
    }
}

/// Masks secret values in text bound for the control plane.
fn mask_secrets(text: &str, env: &HashMap<String, String>, secret_keys: &[String]) -> String {
    let redactor = Redactor::new(secret_values(env, secret_keys));
    String::from_utf8_lossy(&redactor.redact_all(text.as_bytes())).into_owned()
}

fn secret_values(env: &HashMap<String, String>, secret_keys: &[String]) -> Vec<String> {
    secret_keys.iter().filter_map(|k| env.get(k).cloned()).collect()
}

pub async fn stop_container(ctx: &Ctx, req: StopContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let agent = &ctx.agent;
    let _guard = agent.lock_app(&req.app).await;
    let name = container_name(&req.app);
    find_ours(ctx, &name).await?;
    agent.docker.stop(&name, req.remove).await?;
    if req.remove {
        agent.forget_secrets(&req.app);
        if let Err(e) = agent.state.remove(&req.app).await {
            tracing::error!(app = %req.app, error = %e, "failed to update state");
        }
    }
    Ok(CommandResult { summary: if req.remove { "stopped and removed" } else { "stopped" }.into(), detail: None })
}

pub async fn container_status(ctx: &Ctx, req: ContainerStatus) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let name = container_name(&req.app);
    let status = match find_ours(ctx, &name).await? {
        Some(c) => StatusResult { exists: true, state: c.state, image: c.image, container_id: c.id },
        None => StatusResult::default(),
    };
    Ok(CommandResult { summary: if status.exists { status.state.clone() } else { "not found".into() }, detail: Some(Detail::Status(status)) })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn app_names() {
        for ok in ["web", "a", "my-app_2.0", "0day"] {
            assert!(validate_app(ok).is_ok(), "{ok}");
        }
        for bad in ["", "-x", ".x", "Web", "a b", "a/b", "a:b", &"x".repeat(64)] {
            assert!(validate_app(bad).is_err(), "{bad}");
        }
    }

    #[test]
    fn container_names_are_prefixed() {
        assert_eq!(container_name("web"), "transform-web");
    }

    #[test]
    fn ports_reject_zero_and_overflow() {
        let pm = |h, c| PortMapping { host_port: h, container_port: c };
        assert_eq!(parse_ports(&[pm(8080, 80)]).unwrap(), vec![(8080, 80)]);
        assert!(parse_ports(&[pm(0, 80)]).is_err());
        assert!(parse_ports(&[pm(8080, 70000)]).is_err());
    }

    fn http(port: u32, path: &str, status: u32, timeout: u32) -> HealthCheck {
        HealthCheck {
            check: Some(health_check::Check::Http(HttpCheck { port, path: path.into(), expect_status: status })),
            timeout_secs: timeout,
            interval_secs: 0,
        }
    }

    #[test]
    fn health_plan_defaults() {
        let p = HealthPlan::from_request(None, &[]).unwrap();
        assert_eq!(p.probe, Probe::Settle);
        assert_eq!(p.timeout, SETTLE);

        let p = HealthPlan::from_request(Some(&http(0, "", 0, 0)), &[(8080, 80)]).unwrap();
        assert_eq!(p.probe, Probe::Http { port: 8080, path: "/".into(), expect_status: 0 });
        assert_eq!(p.timeout, Duration::from_secs(60));
        assert_eq!(p.interval, Duration::from_secs(2));

        let p = HealthPlan::from_request(Some(&http(9000, "/up", 204, 10)), &[(8080, 80)]).unwrap();
        assert_eq!(p.probe, Probe::Http { port: 9000, path: "/up".into(), expect_status: 204 });
        assert_eq!(p.timeout, Duration::from_secs(10));
    }

    #[test]
    fn health_plan_rejects_bad_input() {
        assert!(HealthPlan::from_request(Some(&http(0, "/", 0, 0)), &[]).is_err(), "no port to default to");
        assert!(HealthPlan::from_request(Some(&http(80, "up", 0, 0)), &[]).is_err(), "path without slash");
        assert!(HealthPlan::from_request(Some(&http(80, "/", 99, 0)), &[]).is_err());
        assert!(HealthPlan::from_request(Some(&http(80, "/", 700, 0)), &[]).is_err());
        assert!(HealthPlan::from_request(Some(&http(70000, "/", 0, 0)), &[]).is_err());
    }

    #[test]
    fn status_matching() {
        assert!(status_matches(0, 200) && status_matches(0, 299));
        assert!(!status_matches(0, 301) && !status_matches(0, 404) && !status_matches(0, 500));
        assert!(status_matches(404, 404) && !status_matches(404, 200));
    }

    #[test]
    fn prev_name_cannot_collide_with_an_app_container() {
        let prev = prev_name(&container_name("web"));
        assert_eq!(prev, "transform-web-PREV");
        // Apps are lowercase-only, so no app container can be named like this.
        assert!(validate_app("web-PREV").is_err());
    }

    #[test]
    fn secrets_are_masked_in_failure_logs() {
        let env = HashMap::from([("TOKEN".to_string(), "hunter2hunter2".to_string()), ("PORT".to_string(), "80".to_string())]);
        let keys = vec!["TOKEN".to_string(), "PORT".to_string()];
        let out = mask_secrets("boot hunter2hunter2 on 80 ok hunter2hunter2", &env, &keys);
        assert_eq!(out, "boot **** on 80 ok ****", "short values are left alone to avoid shredding logs");
    }

    #[test]
    fn registry_auth_parsing() {
        assert!(parse_registry_auth("").unwrap().is_none());
        let b64 = base64::engine::general_purpose::STANDARD
            .encode(r#"{"username":"u","password":"p","serveraddress":"r.example.com"}"#);
        let c = parse_registry_auth(&b64).unwrap().unwrap();
        assert_eq!(c.username.as_deref(), Some("u"));
        assert!(parse_registry_auth("%%%").is_err());
        assert!(parse_registry_auth(&base64::engine::general_purpose::STANDARD.encode("nope")).is_err());
    }
}
