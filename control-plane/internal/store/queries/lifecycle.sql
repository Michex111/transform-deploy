-- name: SetServiceEnvSuspended :one
update service_envs
set suspended_at = case when sqlc.arg('suspended')::bool then coalesce(suspended_at, now()) else null end
where org_id = $1 and id = $2
returning *;

-- name: SetServiceEnvDeleted :one
-- Deleting also ends a suspension: what comes back on restore is a service that runs.
update service_envs
set deleted_at = case when sqlc.arg('deleted')::bool then coalesce(deleted_at, now()) else null end,
    suspended_at = null
where org_id = $1 and id = $2
returning *;

-- name: ListUnfinishedDeployments :many
select * from deployments where service_env_id = $1 and status in ('pending', 'in_progress') order by created_at;

-- name: CountLiveServiceEnvsInEnvironment :one
select count(*) from service_envs where environment_id = $1 and deleted_at is null and current_deployment_id is not null;

-- name: UpdateEnvironment :one
update environments
set name = coalesce(sqlc.narg('name'), name),
    branch = coalesce(sqlc.narg('branch'), branch),
    auto_deploy = coalesce(sqlc.narg('auto_deploy'), auto_deploy),
    host_selector = coalesce(sqlc.narg('host_selector'), host_selector)
where org_id = $1 and project_id = $2 and id = $3
returning *;

-- name: GetServiceByName :one
select * from services where project_id = $1 and name = $2;

-- name: CountActiveServices :one
select count(*) from services where org_id = $1 and status = 'active';
