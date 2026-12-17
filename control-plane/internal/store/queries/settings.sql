-- name: GetServiceEnvSettings :one
select * from service_env_settings where org_id = $1 and service_env_id = $2;

-- name: ListServiceEnvSettingsForProject :many
select ses.* from service_env_settings ses
join service_envs se on se.id = ses.service_env_id
where se.project_id = $1;

-- name: UpsertServiceEnvSettings :one
-- The version counts edits. An empty set of overrides is kept (as {}) so the history of edits stays.
insert into service_env_settings (org_id, service_env_id, overrides, updated_by)
values ($1, $2, $3, sqlc.narg('updated_by'))
on conflict (service_env_id) do update
    set overrides = excluded.overrides, version = service_env_settings.version + 1,
        updated_by = excluded.updated_by, updated_at = now()
returning *;

-- name: SetServiceEnvBaseSpec :exec
update service_envs set base_spec = $2 where id = $1;
