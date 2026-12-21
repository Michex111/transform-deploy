//! Sleep and wake: an idle service's container is paused, frozen with its memory and its port, and resumed on the
//! next request, so waking it is a resume, not a cold start. The control plane decides when a service is idle; the
//! agent only does what it is told.

use crate::{
    deploy::{container_name, find_ours, validate_app},
    dispatch::Ctx,
    error::AgentError,
    pb::{command_result::Detail, *},
};
use std::time::Instant;

pub async fn sleep_container(ctx: &Ctx, req: SleepContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let _guard = ctx.agent.lock_app(&req.app).await;
    let name = container_name(&req.app);
    match find_ours(ctx, &name).await? {
        Some(c) if c.state == "running" || c.state == "paused" => {}
        Some(c) => return Err(AgentError::InvalidArgument(format!("{name} is {} and cannot sleep", c.state))),
        None => return Err(AgentError::NotFound(name)),
    }
    ctx.agent.docker.pause(&name).await?;
    Ok(CommandResult { summary: "asleep".into(), detail: None })
}

pub async fn wake_container(ctx: &Ctx, req: WakeContainer) -> Result<CommandResult, AgentError> {
    validate_app(&req.app)?;
    let _guard = ctx.agent.lock_app(&req.app).await;
    let name = container_name(&req.app);
    if find_ours(ctx, &name).await?.is_none() {
        return Err(AgentError::NotFound(name));
    }
    let start = Instant::now();
    let woke = ctx.agent.docker.unpause(&name).await?;
    let wake_ms = if woke { u32::try_from(start.elapsed().as_millis()).unwrap_or(u32::MAX).max(1) } else { 0 };
    Ok(CommandResult {
        summary: if woke { "awake" } else { "was not asleep" }.into(),
        detail: Some(Detail::Wake(WakeResult { wake_ms })),
    })
}
