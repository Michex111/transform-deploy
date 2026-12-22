-- name: ListRoutes :many
-- Every hostname the router answers, with where it goes. A name routes only while its service
-- environment has a succeeded deployment, is not deleted, and only if the name is verified. A suspended
-- one keeps its names (so they answer 503 instead of 404) but has no upstream. A service that runs several
-- instances has a row for each, except those being replaced (draining), which get no new requests.
select dom.hostname,
       dom.kind,
       dom.org_id,
       dom.service_env_id,
       o.slug      as org_slug,
       s.name      as service_name,
       s.type      as service_type,
       t.host_ip   as upstream_ip,
       t.port      as upstream_port,
       (se.suspended_at is not null or o.suspended_at is not null or ba.paused_at is not null)::bool as suspended,
       (o.suspended_at is not null)::bool as org_suspended,
       (ba.paused_at is not null)::bool as spend_paused,
       coalesce((p.limits ->> 'edge_requests_per_sec')::integer, 0)::integer as org_rate,
       se.project_id,
       e.name      as environment_name,
       (e.branch = pr.default_branch)::boolean as is_default,
       (se.slept_at is not null)::bool as sleeping,
       dom.redirect_to
from domains dom
join service_envs se on se.id = dom.service_env_id
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
join projects pr on pr.id = se.project_id
join orgs o on o.id = dom.org_id
left join plans p on p.id = o.plan_id
left join billing_accounts ba on ba.org_id = o.id
join deployment_targets t on t.deployment_id = se.current_deployment_id
where dom.verified_at is not null
  and se.deleted_at is null and pr.deleting_at is null and o.deleting_at is null
  and se.current_deployment_id is not null
  and (s.type = 'static' or se.suspended_at is not null or o.suspended_at is not null or ba.paused_at is not null or (t.host_ip is not null and t.port is not null))
  and (t.draining_at is null or se.suspended_at is not null or o.suspended_at is not null or ba.paused_at is not null or s.type = 'static')
order by dom.hostname, t.instance;

-- name: GetPlatformDomain :one
select * from domains where service_env_id = $1 and kind = 'platform';

-- name: InsertPlatformDomain :one
-- Takes the name unless somebody else already holds it (then it returns no row).
insert into domains (org_id, service_env_id, hostname, kind, verified_at)
values ($1, $2, $3, 'platform', now())
on conflict do nothing
returning *;

-- name: ListServiceEnvsWithoutPlatformDomain :many
select se.id, se.org_id from service_envs se
where se.current_deployment_id is not null
  and not exists (select 1 from domains d where d.service_env_id = se.id and d.kind = 'platform')
order by se.created_at
limit $1;

-- name: GetPlatformNameParts :one
-- What a platform hostname is made of.
select se.org_id, o.slug as org_slug, s.name as service_name, e.name as env_name, (e.branch = p.default_branch)::boolean as is_default
from service_envs se
join orgs o on o.id = se.org_id
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
join projects p on p.id = se.project_id
where se.id = $1;

-- name: ListDomains :many
select * from domains where org_id = $1 and service_env_id = $2 order by kind, hostname;

-- name: GetDomain :one
select * from domains where org_id = $1 and id = $2;

-- name: CountCustomDomains :one
select count(*) from domains where org_id = $1 and service_env_id = $2 and kind = 'custom';

-- name: CountOrgCustomDomains :one
select count(*) from domains where org_id = $1 and kind = 'custom';

-- name: InsertCustomDomain :one
insert into domains (org_id, service_env_id, hostname, kind, verification_token)
values ($1, $2, $3, 'custom', $4)
returning *;

-- name: VerifyDomain :one
-- Fails with a unique violation when another claim of the name is already verified.
update domains set verified_at = now() where id = $1 and kind = 'custom' and verified_at is null returning *;

-- name: DeleteCustomDomain :execrows
delete from domains where org_id = $1 and id = $2 and kind = 'custom';

-- name: SetDomainRedirect :one
update domains set redirect_to = $3 where org_id = $1 and id = $2 returning *;

-- name: CountRedirectsTo :one
select count(*) from domains where service_env_id = $1 and redirect_to = $2;
