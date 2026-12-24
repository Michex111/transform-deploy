-- name: GetInstallationByProviderID :one
select * from git_installations where provider = $1 and installation_id = $2;

-- name: GetInstallation :one
select * from git_installations where org_id = $1 and id = $2;

-- name: ListInstallations :many
select * from git_installations where org_id = $1 and deleted_at is null order by account_login;

-- name: CreateInstallation :one
insert into git_installations (org_id, provider, installation_id, account_login, account_type)
values ($1, $2, $3, $4, $5)
on conflict (provider, installation_id) do nothing
returning *;

-- name: SetInstallationState :exec
update git_installations
set suspended_at = $3, deleted_at = $4
where provider = $1 and installation_id = $2;

-- name: GetUserByGitHubID :one
select * from users where github_user_id = $1;

-- name: LinkGitHubAccount :execrows
update users set github_user_id = $2, github_login = $3, github_linked_at = coalesce(github_linked_at, now())
where id = $1 and (github_user_id is null or github_user_id = $2);

-- name: GetProjectByRepo :one
select * from projects where provider = $1 and repo_id = $2 and archived_at is null;

-- name: CreateProject :one
insert into projects (org_id, installation_id, provider, repo_id, full_name, default_branch, config_path)
values ($1, $2, $3, $4, $5, $6, $7)
returning *;

-- name: ArchiveProject :execrows
update projects set archived_at = now() where org_id = $1 and id = $2 and archived_at is null;

-- name: UpdateProjectRepo :exec
update projects set full_name = $2, default_branch = $3 where id = $1;

-- name: CreateEnvironment :one
insert into environments (org_id, project_id, name, branch, host_selector)
values ($1, $2, $3, $4, coalesce(sqlc.narg('host_selector')::jsonb, '{}'::jsonb)) returning *;

-- name: GetEnvironment :one
select * from environments where org_id = $1 and project_id = $2 and id = $3;

-- name: DeleteEnvironment :execrows
delete from environments where org_id = $1 and project_id = $2 and id = $3;

-- name: ListEnvironmentsForBranch :many
select * from environments where project_id = $1 and branch = $2 order by name;

-- name: UpsertService :one
insert into services (org_id, project_id, name, type, status) values ($1, $2, $3, $4, 'active')
on conflict (project_id, name) do update set type = excluded.type, status = 'active'
returning *;

-- name: OrphanServicesNotIn :exec
update services set status = 'orphaned'
where project_id = $1 and status = 'active' and not (name = any($2::text[]));

-- name: UpsertServiceEnv :one
insert into service_envs (org_id, project_id, service_id, environment_id) values ($1, $2, $3, $4)
on conflict (service_id, environment_id) do update set service_id = excluded.service_id
returning *;

-- name: InsertPush :one
insert into pushes (org_id, project_id, delivery_id, ref, before_sha, after_sha, pusher, head_message, source, force, only_services, only_environment)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, sqlc.narg('only_services')::text[], sqlc.narg('only_environment'))
on conflict (delivery_id) do nothing
returning *;

-- name: GetPush :one
select * from pushes where id = $1;

-- name: GetPushForProject :one
select * from pushes where org_id = $1 and project_id = $2 and id = $3;

-- name: SetPushStatus :exec
update pushes set status = $2, error = $3, note = $4 where id = $1;

-- name: SetPushCheckRun :exec
update pushes set check_run_id = $2 where id = $1;

-- name: ListPushes :many
select * from pushes
where org_id = $1 and project_id = $2 and ($3::bigint = 0 or seq < $3::bigint)
order by seq desc
limit $4;

-- name: ListDecisionsForPushes :many
select d.*, s.name as service_name, e.name as environment_name
from decisions d
join services s on s.id = d.service_id
join environments e on e.id = d.environment_id
where d.org_id = $1 and d.push_id = any($2::uuid[])
order by s.name, e.name;

-- name: UpsertDecision :one
insert into decisions (org_id, push_id, service_id, environment_id, outcome, reason, content_key, matched_files,
                       build_id, base_sha, release_key, artifact, build_spec, runtime_spec)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
on conflict (push_id, service_id, environment_id) do update
    set outcome = excluded.outcome, reason = excluded.reason, content_key = excluded.content_key,
        matched_files = excluded.matched_files, build_id = excluded.build_id, base_sha = excluded.base_sha,
        release_key = excluded.release_key, artifact = excluded.artifact,
        build_spec = excluded.build_spec, runtime_spec = excluded.runtime_spec
returning id;

-- name: GetCachedBuild :one
select * from builds where service_id = $1 and content_key = $2 and status = 'succeeded';

-- name: GetInflightBuild :one
select * from builds where service_id = $1 and content_key = $2 and status in ('queued', 'running');

-- name: CountBuildsInLastDay :one
-- Builds the organization started in the last 24 hours, for the daily build quota.
select count(*) from builds where org_id = $1 and created_at >= now() - interval '24 hours';

-- name: InsertBuild :one
insert into builds (org_id, service_id, content_key, sha, build_spec) values ($1, $2, $3, $4, $5)
on conflict (service_id, content_key) where status in ('queued', 'running') do nothing
returning *;

-- name: CancelSupersededBuilds :many
-- Queued (not yet running) builds that only older pushes of this service
-- environment asked for, and that the new push does not need, are dropped.
update builds b set status = 'canceled', finished_at = now(), error = 'superseded by a newer push'
where b.service_id = $1 and b.status = 'queued' and b.content_key <> $2
  and exists (
      select 1 from decisions d join pushes p on p.id = d.push_id
      where d.build_id = b.id and d.environment_id = $3 and p.seq < $4)
  and not exists (
      select 1 from decisions d join pushes p on p.id = d.push_id
      where d.build_id = b.id and (d.environment_id <> $3 or p.seq >= $4))
returning b.id;

-- name: GetServiceEnvForDecision :one
select * from service_envs where service_id = $1 and environment_id = $2;

-- name: ListServiceEnvsForProject :many
select se.*, s.name as service_name, e.name as environment_name
from service_envs se
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
where se.org_id = $1 and se.project_id = $2;

-- name: GetProjectByID :one
select * from projects where id = $1;

-- name: GetInstallationByID :one
select * from git_installations where id = $1;

-- name: HasNewerStartedPush :one
-- A later push to the same branch has already begun resolving, so this one is stale.
select exists (
    select 1 from pushes
    where project_id = $1 and ref = $2 and seq > $3 and status in ('resolving', 'resolved')
);

-- name: GetOrgByID :one
select * from orgs where id = $1;

-- name: ReviveInstallation :one
-- The same organization connects an installation again (after uninstalling, or to refresh its account).
update git_installations
set deleted_at = null, suspended_at = null, account_login = $3, account_type = $4
where org_id = $1 and provider = 'github' and installation_id = $2
returning *;

-- name: GetProjectByRepoAny :one
-- Including archived projects: a repository belongs to one project for good, so re-importing revives it.
select * from projects where provider = $1 and repo_id = $2;

-- name: ReviveProject :one
update projects
set archived_at = null, installation_id = $3, full_name = $4, default_branch = $5, config_path = $6
where org_id = $1 and id = $2
returning *;

-- name: ListProjectRepoIDs :many
select repo_id, id from projects where org_id = $1 and archived_at is null;
