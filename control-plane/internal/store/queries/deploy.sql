-- name: GetOrgKey :one
select * from org_keys where org_id = $1;

-- name: InsertOrgKey :one
insert into org_keys (org_id, key_id, wrapped) values ($1, $2, $3)
on conflict (org_id) do nothing
returning *;

-- name: ListOrgKeys :many
select * from org_keys order by org_id;

-- name: SetOrgKey :exec
update org_keys set key_id = $2, wrapped = $3 where org_id = $1;

-- name: ListEnvVars :many
select * from env_vars where org_id = $1 and service_env_id = $2 order by key;

-- name: UpsertEnvVar :exec
insert into env_vars (org_id, service_env_id, key, value_enc, is_secret, updated_by)
values ($1, $2, $3, $4, $5, $6)
on conflict (service_env_id, key) do update
    set value_enc = excluded.value_enc, is_secret = excluded.is_secret, updated_by = excluded.updated_by,
        version = env_vars.version + 1, updated_at = now();

-- name: DeleteEnvVar :execrows
delete from env_vars where org_id = $1 and service_env_id = $2 and key = $3;

-- name: CountEnvVars :one
select count(*) from env_vars where service_env_id = $1;

-- name: BumpEnvVersion :one
update service_envs set env_version = env_version + 1 where org_id = $1 and id = $2 returning *;

-- name: LockServiceEnv :one
select * from service_envs where id = $1 for update;

-- name: GetServiceEnvForOrg :one
select * from service_envs where org_id = $1 and id = $2;

-- name: GetServiceEnvDetail :one
-- Everything needed to describe, place and deploy a service environment.
select se.*, s.name as service_name, s.type as service_type, s.status as service_status,
       e.name as environment_name, e.branch as environment_branch, e.host_selector,
       p.full_name as project_name, p.default_branch
from service_envs se
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
join projects p on p.id = se.project_id
where se.id = $1;

-- name: ListServiceEnvViews :many
-- Service environments with where they run, for one project or one id.
select se.*, s.name as service_name, s.type as service_type, s.status as service_status,
       e.name as environment_name, h.name as host_name, t.port as host_port
from service_envs se
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
left join deployment_targets t on t.deployment_id = se.current_deployment_id and t.instance = 0
left join hosts h on h.id = t.host_id
where se.org_id = $1
  and (sqlc.narg('project_id')::uuid is null or se.project_id = sqlc.narg('project_id')::uuid)
  and (sqlc.narg('id')::uuid is null or se.id = sqlc.narg('id')::uuid)
  and (sqlc.arg('include_deleted')::bool or se.deleted_at is null)
order by s.name, e.name;

-- name: InsertDeployment :one
insert into deployments (org_id, service_env_id, build_id, push_id, decision_id, release_key, trigger, status, error,
                         sha, artifact, runtime_spec, service_type, env_version, push_seq, force, requested_by, finished_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17,
        case when $8 in ('superseded', 'skipped', 'failed', 'canceled') then now() end)
on conflict (decision_id) where decision_id is not null do nothing
returning *;

-- name: GetDeployment :one
select * from deployments where id = $1;

-- name: GetDeploymentForOrg :one
select * from deployments where org_id = $1 and id = $2;

-- name: ListServiceEnvDeployments :many
select * from deployments
where org_id = $1 and service_env_id = $2
order by created_at desc, id desc
limit $3;

-- name: NewerPushDeploymentExists :one
-- A deployment from a later push to this service environment is already waiting, running or live.
select exists (
    select 1 from deployments
    where service_env_id = $1 and push_seq is not null and push_seq > $2
      and status in ('pending', 'in_progress', 'succeeded')
);

-- name: SupersedePendingDeployments :many
update deployments
set status = 'superseded', finished_at = now(), error = 'replaced by a newer deployment'
where service_env_id = $1 and status = 'pending' and id <> $2
returning id;

-- name: OtherActiveDeployment :one
select exists (select 1 from deployments where service_env_id = $1 and status = 'in_progress' and id <> $2);

-- name: StartDeployment :one
update deployments
set status = 'in_progress', started_at = coalesce(started_at, now()), attempts = attempts + 1,
    release_key = $2, env_version = $3
where id = $1 and status = 'pending'
returning *;

-- name: FinishDeployment :one
update deployments
set status = $2, error = $3, finished_at = now()
where id = $1 and status in ('pending', 'in_progress')
returning *;

-- name: RequestDeploymentCancel :one
update deployments set cancel_requested_at = coalesce(cancel_requested_at, now())
where org_id = $1 and id = $2 and status in ('pending', 'in_progress')
returning *;

-- name: AdvanceServiceEnv :exec
-- The deployed pointer moves only when a deployment succeeded.
update service_envs
set deployed_release_key = $2, deployed_content_key = $3, last_deployed_sha = $4,
    current_build_id = $5, current_deployment_id = $6, deployed_instances = $7
where id = $1;

-- name: InsertDeploymentTarget :one
insert into deployment_targets (org_id, deployment_id, host_id, request_id, app, port, host_ip, instance)
values ($1, $2, $3, $4, $5, $6, sqlc.narg('host_ip'), sqlc.arg('instance')::int)
returning *;

-- name: InsertKeptDeploymentTarget :one
-- An instance a deployment leaves running as it is. It is already succeeded, since nothing is sent to it.
insert into deployment_targets (org_id, deployment_id, host_id, request_id, app, port, host_ip, instance, kept, status, finished_at)
values ($1, $2, $3, $4, $5, $6, sqlc.narg('host_ip'), sqlc.arg('instance')::int, true, 'succeeded', sqlc.arg('running_since')::timestamptz)
returning *;

-- name: GetDeploymentTarget :one
-- One target of the deployment: the first instance (the only one unless the service runs several).
select * from deployment_targets where deployment_id = $1 order by instance, created_at desc limit 1;

-- name: GetDeploymentTargetOfInstance :one
select * from deployment_targets where deployment_id = $1 and instance = $2;

-- name: ListDeploymentTargets :many
select t.*, h.name as host_name from deployment_targets t join hosts h on h.id = t.host_id
where t.deployment_id = $1 order by t.instance, t.created_at;

-- name: ListTargetsOfDeployment :many
select * from deployment_targets where deployment_id = $1 order by instance, created_at;

-- name: ClearDrainingOfDeployment :exec
update deployment_targets set draining_at = null where deployment_id = $1 and draining_at is not null;

-- name: SetTargetDraining :exec
-- Takes an instance out of the router's rotation (draining) or puts it back.
update deployment_targets set draining_at = case when sqlc.arg('draining')::bool then now() end where id = $1;

-- name: ClearStaleDraining :execrows
-- A rollout that died with an instance out of rotation must not leave it there: only a deployment in
-- progress has a reason to drain anything.
update deployment_targets t set draining_at = null
from deployments d
where d.id = t.deployment_id and t.draining_at is not null and t.draining_at < now() - interval '1 minute'
  and not exists (select 1 from deployments x where x.service_env_id = d.service_env_id and x.status = 'in_progress');

-- name: FinishDeploymentTarget :exec
update deployment_targets
set status = $2, detail = $3, log_tail = $4, error_code = $5, finished_at = now()
where id = $1;

-- name: SetDeploymentTargetStatus :exec
update deployment_targets set status = $2 where id = $1 and finished_at is null;

-- name: InsertDeploymentEvent :exec
insert into deployment_events (org_id, deployment_id, kind, message) values ($1, $2, $3, $4);

-- name: InsertDeploymentEventOnce :exec
-- Not again when the deployment's latest event already says the same: a wait that is retried every few
-- seconds is one line in its history, not hundreds.
insert into deployment_events (org_id, deployment_id, kind, message)
select $1, $2, $3, $4
where not exists (
    select 1 from (select kind, message from deployment_events where deployment_id = $2 order by id desc limit 1) last
    where last.kind = $3 and last.message = $4);

-- name: ListDeploymentEvents :many
select * from deployment_events where org_id = $1 and deployment_id = $2 order by id limit $3;

-- name: GetPortAllocationOnHost :one
select * from port_allocations where host_id = $1 and service_env_id = $2 and instance = $3;

-- name: LockHostPorts :exec
select pg_advisory_xact_lock(hashtextextended('ports:' || $1::text, 0));

-- name: AllocatePort :one
-- The lowest free port of the range on the host (that no service and no sandbox holds), or no row when the range is full.
insert into port_allocations (host_id, port, service_env_id, instance)
select $1, p, $2, sqlc.arg('instance')::int from generate_series($3::int, $4::int) as p
where not exists (select 1 from port_allocations a where a.host_id = $1 and a.port = p)
  and not exists (select 1 from sandbox_ports s where s.host_id = $1 and s.port = p)
order by p
limit 1
returning *;

-- name: DeletePortAllocation :exec
delete from port_allocations where host_id = $1 and service_env_id = $2 and instance = $3;

-- name: ListReservations :many
-- What is running or about to run on each host, for placement: the runtime spec of the
-- deployment in flight, else of the one that is live (null when neither is known yet).
select a.host_id, a.service_env_id, a.instance,
       coalesce(
           (select d.runtime_spec from deployments d where d.service_env_id = a.service_env_id and d.status = 'in_progress' limit 1),
           (select d.runtime_spec from deployments d where d.id = se.current_deployment_id)
       )::jsonb as runtime_spec
from port_allocations a
join service_envs se on se.id = a.service_env_id;

-- name: ListDecisionsToDeploy :many
-- Build decisions whose build succeeded and that nobody deployed, and that no later push has overruled.
select d.id as decision_id, p.force as push_force, d.org_id, d.service_id, d.environment_id, d.build_id, d.runtime_spec, d.push_id,
       p.seq as push_seq, p.after_sha, b.image_digest, b.artifact_sha256, b.sha as build_sha, s.type as service_type
from decisions d
join pushes p on p.id = d.push_id
join builds b on b.id = d.build_id and b.org_id = d.org_id
join services s on s.id = d.service_id
where d.outcome = 'build' and b.status = 'succeeded'
  and (sqlc.narg('build_id')::uuid is null or d.build_id = sqlc.narg('build_id')::uuid)
  and d.created_at > now() - interval '2 days'
  and not exists (select 1 from deployments dep where dep.decision_id = d.id)
  and not exists (
      select 1 from decisions d2 join pushes p2 on p2.id = d2.push_id
      where d2.service_id = d.service_id and d2.environment_id = d.environment_id and p2.seq > p.seq)
order by p.seq
limit sqlc.arg('max_rows')::int;

-- name: ListStuckDeployments :many
-- Deployments a job should be handling but may not be (a crashed replica, a lost job).
select id from deployments
where (status = 'pending' and created_at < now() - interval '2 minutes')
   or (status = 'in_progress' and started_at < now() - make_interval(secs => $1::float8))
limit 100;

-- name: GetDecision :one
select * from decisions where id = $1;

-- name: SupersedePendingPushDeployments :exec
-- A newer push has decided for this service environment, so deployments that older pushes
-- still have waiting are obsolete, whatever the newer push decided.
update deployments
set status = 'superseded', finished_at = now(), error = 'replaced by a newer push'
where service_env_id = $1 and status = 'pending' and push_seq is not null and push_seq < $2;

-- name: SetDeploymentProviderID :exec
update deployments set provider_id = $2 where id = $1;

-- name: GetEnvChangeBase :one
-- What a changed environment should redeploy: the newest deployment that is running or ran.
select * from deployments where service_env_id = $1 and status in ('in_progress', 'succeeded')
order by created_at desc, id desc limit 1;

-- name: HasPendingDeployment :one
select exists (select 1 from deployments where service_env_id = $1 and status = 'pending');

-- name: LastRuntimeSpecForBuild :one
-- How a build was last configured to run in this service environment, for rolling back to it.
select runtime_spec from (
    select d.runtime_spec, d.created_at from deployments d
    where d.service_env_id = $1 and d.build_id = $2 and d.status = 'succeeded'
    union all
    select dec.runtime_spec, dec.created_at from decisions dec
    where dec.service_id = $3 and dec.environment_id = $4 and dec.build_id = $2 and dec.runtime_spec is not null
) x
order by created_at desc limit 1;

-- name: UpdateHostSettings :one
update hosts set labels = $2, cpus = $3, mem_total = $4, private_ip = $5, overridden = $6 where id = $1 returning *;

-- name: HasDeploymentEvent :one
select exists (select 1 from deployment_events where deployment_id = $1 and kind = $2);

-- name: ListEnvVarAuthors :many
select v.key, coalesce(nullif(u.display_name, ''), u.username)::text as display_name from env_vars v join users u on u.id = v.updated_by
where v.org_id = $1 and v.service_env_id = $2;

-- name: ListSharedEnvVars :many
select s.*, coalesce(nullif(u.display_name, ''), u.username, '')::text as author from shared_env_vars s
left join users u on u.id = s.updated_by
where s.org_id = $1 order by s.key;

-- name: GetSharedEnvVar :one
select * from shared_env_vars where org_id = $1 and key = $2 for update;

-- name: UpsertSharedEnvVar :one
insert into shared_env_vars (org_id, key, value_enc, is_secret, projects, updated_by)
values ($1, $2, $3, $4, $5, $6)
on conflict (org_id, key) do update
    set value_enc = excluded.value_enc, is_secret = excluded.is_secret, projects = excluded.projects,
        updated_by = excluded.updated_by, updated_at = now()
returning *;

-- name: DeleteSharedEnvVar :one
delete from shared_env_vars where org_id = $1 and key = $2 returning *;

-- name: ListSharedEnvVarsForServiceEnv :many
select s.* from shared_env_vars s
join service_envs se on se.org_id = s.org_id and se.project_id = any (s.projects)
where s.org_id = $1 and se.id = $2 order by s.key;

-- name: ListServiceEnvIDsOfProjects :many
select id from service_envs
where org_id = @org_id and project_id = any (@projects::uuid[]) and deleted_at is null
order by id;
