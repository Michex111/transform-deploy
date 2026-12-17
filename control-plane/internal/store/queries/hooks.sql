-- name: InsertDeployHook :one
insert into deploy_hooks (org_id, project_id, environment_id, name, token_hash, token_hint, created_by)
values ($1, $2, $3, $4, $5, $6, sqlc.narg('created_by'))
returning *;

-- name: ListDeployHooks :many
select h.*, e.name as environment_name
from deploy_hooks h
join environments e on e.id = h.environment_id
where h.org_id = $1 and h.project_id = $2 and h.revoked_at is null
order by h.created_at;

-- name: CountDeployHooks :one
select count(*) from deploy_hooks where project_id = $1 and revoked_at is null;

-- name: RevokeDeployHook :execrows
update deploy_hooks set revoked_at = now() where org_id = $1 and project_id = $2 and id = $3 and revoked_at is null;

-- name: GetDeployHookByToken :one
select h.*, e.name as environment_name, e.branch as environment_branch
from deploy_hooks h
join environments e on e.id = h.environment_id
where h.token_hash = $1 and h.revoked_at is null;

-- name: TouchDeployHook :one
-- Claims a call: at most one per interval, so a stuck loop on the caller's side cannot flood the queue.
update deploy_hooks set last_used_at = now()
where id = $1 and (last_used_at is null or last_used_at < now() - make_interval(secs => sqlc.arg('min_interval_seconds')::float8))
returning id;
