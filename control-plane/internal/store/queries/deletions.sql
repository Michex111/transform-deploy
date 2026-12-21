-- name: MarkProjectDeleting :one
-- Archived as well, so that every lookup of an active project already misses it.
update projects set deleting_at = now(), archived_at = coalesce(archived_at, now())
where org_id = $1 and id = $2 and deleting_at is null
returning *;

-- name: MarkOrgDeleting :one
update orgs set deleting_at = now() where id = $1 and deleting_at is null returning *;

-- name: MarkOrgProjectsDeleting :exec
update projects set deleting_at = now(), archived_at = coalesce(archived_at, now()) where org_id = $1 and deleting_at is null;

-- name: ListDeletingProjects :many
select * from projects where deleting_at is not null order by deleting_at limit 20;

-- name: ListDeletingOrgs :many
select * from orgs where deleting_at is not null order by deleting_at limit 20;

-- name: MarkProjectStopped :one
-- The first caller stops the project's services; later ones see no row.
update projects set deletion_stopped_at = now() where id = $1 and deletion_stopped_at is null returning *;

-- name: MarkOrgStopped :one
update orgs set deletion_stopped_at = now() where id = $1 and deletion_stopped_at is null returning *;

-- name: SoftDeleteProjectServiceEnvs :many
update service_envs set deleted_at = coalesce(deleted_at, now()) where project_id = $1 returning id;

-- name: ListProjectServiceEnvIDs :many
select id from service_envs where project_id = $1;

-- name: RemoveProjectVolumesNow :exec
update volumes set delete_after = now(), updated_at = now()
where service_env_id in (select id from service_envs where project_id = $1) and status = 'active'
  and (delete_after is null or delete_after > now());

-- name: CountProjectVolumesLeft :one
select count(*)::int from volumes v join service_envs se on se.id = v.service_env_id
where se.project_id = $1 and v.status <> 'removed';

-- name: ListProjectBuildIDs :many
select b.id from builds b join services s on s.id = b.service_id where s.project_id = $1;

-- name: DeleteRuntimeLogsOf :exec
delete from runtime_logs where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteServiceMetricsOf :exec
delete from service_metrics where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteRequestMetricsOf :exec
delete from request_metrics where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteEdgeRequestsOf :exec
delete from edge_requests where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteSpansOf :exec
delete from spans where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteWebVitalsOf :exec
delete from web_vitals where org_id = $1 and (cardinality(sqlc.arg('ids')::uuid[]) = 0 or service_env_id = any(sqlc.arg('ids')::uuid[]));

-- name: DeleteProjectRow :exec
delete from projects where id = $1;

-- name: DeleteOrgRow :exec
delete from orgs where id = $1;

-- name: CountOrgProjects :one
select count(*)::int from projects where org_id = $1;

-- name: ListOrgBlobStoreIDs :many
select id from blob_stores where org_id = $1;

-- name: NotifyRoutes :exec
select pg_notify('transform_routes', '');
