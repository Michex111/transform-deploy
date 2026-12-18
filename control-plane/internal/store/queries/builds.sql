-- name: GetBuild :one
select * from builds where id = $1;

-- name: GetBuildForOrg :one
select * from builds where org_id = $1 and id = $2;

-- name: ListServiceBuilds :many
select * from builds
where org_id = $1 and service_id = $2
order by created_at desc, id desc
limit $3;

-- name: GetBuildSource :one
-- Everything a worker needs to fetch a build's commit, and nothing a build may see.
select b.id as build_id, b.org_id, b.service_id, b.sha, b.content_key, b.build_spec,
       s.name as service_name, s.type as service_type,
       p.repo_id, p.full_name, gi.installation_id, gi.suspended_at
from builds b
join services s on s.id = b.service_id and s.org_id = b.org_id
join projects p on p.id = s.project_id and p.org_id = s.org_id
join git_installations gi on gi.id = p.installation_id and gi.org_id = p.org_id
where b.id = $1;

-- name: CountRunningOrgBuilds :one
-- Builds of the organization that a live worker is on, other than this one.
select count(*) from builds
where org_id = $1 and status = 'running' and id <> $2 and heartbeat_at > now() - make_interval(secs => $3::float8);

-- name: ClaimBuild :one
-- A build is claimable when it is queued, or running under a worker that stopped
-- heartbeating. A cancellation request wins over a claim.
update builds
set status = 'running', worker = $2, heartbeat_at = now(), started_at = coalesce(started_at, now()),
    attempts = attempts + 1, error = null, failure = null
where builds.id = $1 and cancel_requested_at is null
  and not exists (select 1 from orgs o where o.id = builds.org_id and o.suspended_at is not null)
  and (status = 'queued' or (status = 'running' and heartbeat_at < now() - make_interval(secs => $3::float8)))
returning *;

-- name: HeartbeatBuild :one
-- Returns the cancellation request, or no row when the claim was lost.
update builds set heartbeat_at = now()
where id = $1 and worker = $2 and status = 'running'
returning cancel_requested_at;

-- name: ReleaseBuild :exec
-- Back to the queue after an infrastructure failure, so the retry can claim it.
update builds set status = 'queued', worker = null, heartbeat_at = null
where id = $1 and worker = $2 and status = 'running';

-- name: FinishBuildSucceeded :one
update builds
set status = 'succeeded', image_digest = $3, artifact_sha256 = $4, image_size = $5, artifact_size = $6,
    finished_at = now(), heartbeat_at = null, error = null, failure = null
where id = $1 and worker = $2 and status = 'running'
returning *;

-- name: FinishBuildFailed :one
update builds
set status = $3, failure = $4, error = $5, finished_at = now(), heartbeat_at = null
where id = $1 and worker = $2 and status = 'running'
returning *;

-- name: RequestBuildCancel :one
-- A queued build is canceled at once; a running one is told to stop by its worker.
update builds
set cancel_requested_at = coalesce(cancel_requested_at, now()),
    status = case when status = 'queued' then 'canceled' else status end,
    finished_at = case when status = 'queued' then now() else finished_at end,
    error = case when status = 'queued' then 'canceled' else error end
where org_id = $1 and id = $2 and status in ('queued', 'running')
returning *;

-- name: SetBuildLogKey :exec
update builds set log_key = $2, log_bytes = $3, log_truncated = $4 where id = $1;

-- name: InsertBuildLog :copyfrom
insert into build_logs (build_id, seq, at, stream, line) values ($1, $2, $3, $4, $5);

-- name: ListBuildLogs :many
select seq, at, stream, line from build_logs where build_id = $1 and seq > $2 order by seq limit $3;

-- name: DeleteBuildLogs :exec
delete from build_logs where build_id = $1;

-- name: ListLiveBuilds :many
-- For the janitor: of the given builds, the ones a live worker is running.
select id from builds
where id = any($1::uuid[]) and status = 'running' and heartbeat_at > now() - make_interval(secs => $2::float8);
