-- name: ListRedirects :many
select * from cdn_redirects where service_env_id = $1 order by seq;

-- name: CountRedirects :one
select count(*) from cdn_redirects where service_env_id = $1;

-- name: LockCdn :exec
-- Serializes changes to one service environment's redirects and routing rules (counts and order must hold).
select pg_advisory_xact_lock(hashtextextended('cdn:' || sqlc.arg('service_env_id')::uuid, 0));

-- name: InsertRedirect :one
insert into cdn_redirects (service_env_id, org_id, source, source_key, destination, status, case_sensitive)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (service_env_id, source_key) do nothing
returning *;

-- name: UpdateRedirect :one
update cdn_redirects set source = $3, source_key = $4, destination = $5, status = $6, case_sensitive = $7
where service_env_id = $1 and id = $2 returning *;

-- name: DeleteRedirect :execrows
delete from cdn_redirects where service_env_id = $1 and id = $2;

-- name: ListRoutingRules :many
select * from cdn_routes where service_env_id = $1 order by position, created_at;

-- name: InsertRoute :one
insert into cdn_routes (service_env_id, org_id, position, name, description, enabled, conditions, case_sensitive, actions)
values ($1, $2, (select coalesce(max(position), 0) + 1 from cdn_routes where service_env_id = $1), $3, $4, $5, $6, $7, $8)
returning *;

-- name: UpdateRoute :one
update cdn_routes set name = $3, description = $4, enabled = $5, conditions = $6, case_sensitive = $7, actions = $8, updated_at = now()
where service_env_id = $1 and id = $2 returning *;

-- name: SetRoutePosition :exec
update cdn_routes set position = $3, updated_at = now() where service_env_id = $1 and id = $2;

-- name: DeleteRoute :one
delete from cdn_routes where service_env_id = $1 and id = $2 returning name;

-- name: InsertCdnHistory :exec
insert into cdn_history (service_env_id, org_id, actor, text) values ($1, $2, $3, $4);

-- name: ListCdnHistory :many
select * from cdn_history where service_env_id = $1 order by at desc, id limit 200;

-- name: InsertPurge :one
insert into cdn_purges (service_env_id, org_id, actor, kind, targets, layer) values ($1, $2, $3, $4, $5, $6) returning *;

-- name: ListPurges :many
select * from cdn_purges where service_env_id = $1 order by at desc, seq desc limit 100;

-- name: PurgesSince :many
-- Purges for the routers to apply, oldest first.
select seq, service_env_id, kind, targets, layer from cdn_purges where seq > $1 order by seq limit 10000;

-- name: MaxPurgeSeq :one
select coalesce(max(seq), 0)::bigint from cdn_purges;

-- name: ListCdnConfigs :many
-- Every service environment's redirects and enabled routing rules, for the routers.
select se.id as service_env_id,
       coalesce((select jsonb_agg(jsonb_build_object('source', r.source, 'destination', r.destination, 'status', r.status,
                 'case_sensitive', r.case_sensitive) order by r.seq) from cdn_redirects r where r.service_env_id = se.id), '[]')::jsonb as redirects,
       coalesce((select jsonb_agg(jsonb_build_object('id', r.id, 'name', r.name, 'conditions', r.conditions,
                 'case_sensitive', r.case_sensitive, 'actions', r.actions) order by r.position, r.created_at)
                 from cdn_routes r where r.service_env_id = se.id and r.enabled), '[]')::jsonb as routes
from service_envs se
where exists (select 1 from cdn_redirects r where r.service_env_id = se.id)
   or exists (select 1 from cdn_routes r where r.service_env_id = se.id and r.enabled);

-- name: PruneCdn :exec
with h as (delete from cdn_history where cdn_history.at < sqlc.arg('before'))
delete from cdn_purges where cdn_purges.at < sqlc.arg('before');
