-- name: SumOrgDesiredInstances :one
-- Instances wanted across the organization's active services that are neither suspended nor deleted (what
-- max_instances caps); the platform's own counting for the Usage page.
select coalesce(sum(se.deployed_instances), 0)::bigint from service_envs se
join services s on s.id = se.service_id and s.org_id = se.org_id
where se.org_id = $1 and s.status = 'active' and se.suspended_at is null and se.deleted_at is null;

-- name: LargestOrgDiskBytes :one
-- The size of the biggest disk that still holds data: disk_max_gb caps one disk, not the total.
select coalesce(max(size_bytes), 0)::bigint from volumes where org_id = $1 and status = 'active';

-- name: CountOrgBuildsRunningNow :one
-- Builds a live worker is on (heartbeat within the given seconds), for the Usage page.
select count(*) from builds
where org_id = $1 and status = 'running' and heartbeat_at > now() - make_interval(secs => sqlc.arg(stale_secs)::float8);
