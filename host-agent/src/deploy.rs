//! Container commands: deploy, stop, status.
//!
//! Phase 3 extends `deploy_container` with the health gate and rollback.

use crate::{
    dispatch::Ctx,
    docker::{Container, DeploySpec, LABEL_APP, LABEL_DEPLOY_ID, LABEL_MANAGED},
    error::AgentError,
    pb::{command_result::Detail, *},
    state::AppRecord,
};
use base64::Engine as _;
use bollard::auth::DockerCredentials;
use std::{collections::HashMap, future::Future};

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
async fn find_ours(ctx: &Ctx, name: &str) -> Result<Option<Container>, AgentError> {
    match ctx.agent.docker.status(name).await? {
        Some(c) if !c.managed => Err(AgentError::AlreadyExists(format!(
            "container {name} exists but is not managed by this agent; refusing to touch it"
        ))),
        found => Ok(found),
    }
}

/// Runs `fut` unless the command is cancelled first.
async fn cancellable<T>(ctx: &Ctx, fut: impl Future<Output = Result<T, AgentError>>) -> Result<T, AgentError> {
    tokio::select! {
        _ = ctx.cancel.cancelled() => Err(AgentError::Cancelled),
        r = fut => r,
    }
}

pub async fn deploy_container(ctx: &Ctx, req: DeployContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    if req.image.is_empty() {
        return Err(AgentError::InvalidArgument("image is required".into()));
    }
    let ports = parse_ports(&req.ports)?;
    let creds = parse_registry_auth(&req.registry_auth)?;
    let agent = &ctx.agent;
    let _guard = agent.lock_app(&req.app).await;

    let name = container_name(&req.app);
    find_ours(ctx, &name).await?; // fail before pulling anything

    ctx.progress("pulling", &req.image).await;
    cancellable(ctx, async { Ok(agent.docker.pull(&req.image, creds).await?) }).await?;

    ctx.progress("starting", &name).await;
    let labels = HashMap::from([
        (LABEL_MANAGED.to_string(), "true".to_string()),
        (LABEL_APP.to_string(), req.app.clone()),
        (LABEL_DEPLOY_ID.to_string(), ctx.request_id.clone()),
    ]);
    // Replace the old container (if any) and start the new one. A cancel
    // mid-way can leave the app stopped; Phase 3 adds rollback for that.
    let container_id = cancellable(ctx, async {
        agent.docker.remove_if_exists(&name).await?;
        Ok(agent
            .docker
            .create_and_start(DeploySpec {
                name: name.clone(),
                image: req.image.clone(),
                env: req.env.clone(),
                ports: ports.clone(),
                labels,
            })
            .await?)
    })
    .await?;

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

pub async fn stop_container(ctx: &Ctx, req: StopContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let agent = &ctx.agent;
    let _guard = agent.lock_app(&req.app).await;
    let name = container_name(&req.app);
    find_ours(ctx, &name).await?;
    agent.docker.stop(&name, req.remove).await?;
    if req.remove {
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
