-- name: EnsurePlatformKey :one
-- The key named $1, made with $2 if there is none yet.
with made as (
    insert into platform_keys (name, key) values ($1, $2) on conflict (name) do nothing returning key
)
select key from made
union all
select key from platform_keys where name = $1
limit 1;

-- name: GetOrgProtection :one
select * from org_protection where org_id = $1;

-- name: UpsertOrgProtection :one
insert into org_protection (org_id, mode, password_hash, shareable_links, link_key)
values ($1, $2, $3, $4, $5)
on conflict (org_id) do update set mode = excluded.mode, password_hash = excluded.password_hash,
    shareable_links = excluded.shareable_links, link_key = excluded.link_key, updated_at = now()
returning *;

-- name: GetProjectProtection :one
select * from project_protection where project_id = $1;

-- name: UpsertProjectProtection :one
insert into project_protection (project_id, org_id, mode, password_hash)
values ($1, $2, $3, $4)
on conflict (project_id) do update set mode = excluded.mode, password_hash = excluded.password_hash, updated_at = now()
returning *;

-- name: ListProtectionPolicies :many
-- What the routers enforce for every service environment whose deployment protection is not off (production is
-- skipped by the router, which knows which environment that is).
select se.id as service_env_id, se.org_id, eff.mode::text as mode, coalesce(eff.password_hash, '')::text as password_hash,
       coalesce(op.shareable_links, false) as shareable_links, op.link_key,
       coalesce(pp.bypass_hash, '')::text as bypass_hash, coalesce(pp.trusted_ips, '{}')::text[] as trusted_ips
from service_envs se
left join project_protection pp on pp.project_id = se.project_id
left join org_protection op on op.org_id = se.org_id
cross join lateral (
    select case when pp.mode is not null and pp.mode <> 'inherit' then pp.mode else coalesce(op.mode, 'off') end as mode,
           case when pp.mode is not null and pp.mode <> 'inherit' then pp.password_hash else op.password_hash end as password_hash
) eff
where eff.mode <> 'off';


-- name: GetHostTarget :one
-- The service environment a hostname of the organization serves, and whether it is production.
select d.service_env_id, se.project_id, (e.branch = p.default_branch)::boolean as is_default
from domains d
join service_envs se on se.id = d.service_env_id
join environments e on e.id = se.environment_id
join projects p on p.id = se.project_id
where d.org_id = $1 and lower(d.hostname) = lower(sqlc.arg('hostname')::text);

-- name: SetProjectTrustedIPs :one
update project_protection set trusted_ips = $2, updated_at = now() where project_id = $1 returning *;

-- name: SetProjectBypass :one
-- The row is made when the project follows its team and has none yet.
insert into project_protection (project_id, org_id, mode, bypass_hash) values ($1, $2, 'inherit', $3)
on conflict (project_id) do update set bypass_hash = excluded.bypass_hash, updated_at = now()
returning *;
