-- name: ListOrgDiskServiceEnvs :many
-- The organization's service environments that have a disk with data (attached or kept after a detach).
select distinct v.service_env_id from volumes v
join service_envs se on se.id = v.service_env_id
where v.org_id = $1 and v.status <> 'removed' and se.deleted_at is null;

-- name: CountRestarts :one
-- How often a service environment's containers were started again, or exited on their own, in a window.
select count(*)::int from service_events
where org_id = $1 and service_env_id = $2 and kind in ('instance.restarted', 'instance.crashed', 'instance.oom')
  and created_at >= sqlc.arg('from')::timestamptz and created_at < sqlc.arg('to')::timestamptz;
