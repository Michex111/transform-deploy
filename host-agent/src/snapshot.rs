//! `SnapshotContainer`: a sandbox's filesystem saved as an image and pushed to the platform registry, so that a
//! later sandbox can start from it. The local copy is removed once the registry has it.

use crate::{
    deploy::{container_name, find_ours, parse_registry_auth, validate_app},
    dispatch::Ctx,
    error::AgentError,
    isolation,
    pb::{command_result::Detail, *},
};

pub async fn snapshot_container(ctx: &Ctx, req: SnapshotContainer) -> Result<CommandResult, AgentError> {
    if !ctx.agent.cfg.sandboxes {
        return Err(AgentError::Unimplemented("snapshot_container"));
    }
    validate_app(&req.app)?;
    if !isolation::is_sandbox(&req.app) {
        return Err(AgentError::InvalidArgument(format!("{} is not a sandbox; only sandboxes are snapshotted", req.app)));
    }
    let (repo, tag) = isolation::snapshot_ref(&req.image)?;
    let creds = parse_registry_auth(&req.registry_auth)?;
    let _guard = ctx.agent.lock_app(&req.app).await;
    let name = container_name(&req.app);
    match find_ours(ctx, &name).await? {
        Some(c) if c.state == "running" => {}
        Some(c) => return Err(AgentError::InvalidArgument(format!("{name} is {}, not running", c.state))),
        None => return Err(AgentError::NotFound(name)),
    }
    let docker = &ctx.agent.docker;
    ctx.progress("commit", "saving the filesystem").await;
    docker.commit(&name, &repo, &tag).await?;
    let image = format!("{repo}:{tag}");
    let pushed = async {
        ctx.progress("push", "uploading to the registry").await;
        let digest = docker.push(&repo, &tag, creds).await?;
        let (size_bytes, repo_digests) = docker.image_size(&image).await?;
        let digest = digest.or_else(|| {
            repo_digests.iter().find_map(|d| d.strip_prefix(&format!("{repo}@")).map(str::to_string))
        });
        Ok::<_, AgentError>((size_bytes, digest.unwrap_or_default()))
    }
    .await;
    // The registry holds the snapshot now (or the push failed): the host keeps no copy either way.
    let _ = docker.remove_image(&image).await;
    let (size_bytes, digest) = pushed?;
    Ok(CommandResult { summary: "snapshot pushed".into(), detail: Some(Detail::Snapshot(SnapshotResult { size_bytes, digest })) })
}
