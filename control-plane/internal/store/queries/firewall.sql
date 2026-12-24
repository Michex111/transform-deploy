-- name: GetFirewallConfig :one
select * from firewall_configs where service_env_id = $1;

-- name: EnsureFirewallConfig :one
insert into firewall_configs (service_env_id, org_id, live, draft) values ($1, $2, $3, $3)
on conflict (service_env_id) do update set service_env_id = excluded.service_env_id
returning *;

-- name: LockFirewallConfig :one
select * from firewall_configs where service_env_id = $1 for update;

-- name: SetFirewallDraft :one
update firewall_configs set draft = $2, draft_at = now(), updated_at = now() where service_env_id = $1 returning *;

-- name: PublishFirewall :one
update firewall_configs set live = draft, version = version + 1, updated_at = now() where service_env_id = $1 returning *;

-- name: DiscardFirewallDraft :one
update firewall_configs set draft = live, draft_at = now(), updated_at = now() where service_env_id = $1 returning *;

-- name: SetAttackMode :one
update firewall_configs set attack_enabled = $2, attack_until = $3, updated_at = now() where service_env_id = $1 returning *;

-- name: InsertFirewallAudit :exec
insert into firewall_audit (service_env_id, org_id, at, actor, kind, text) values ($1, $2, $3, $4, $5, $6);

-- name: ListFirewallAudit :many
select * from firewall_audit
where service_env_id = $1 and at >= $2 and at <= $3 and (sqlc.narg('kind')::text is null or kind = sqlc.narg('kind'))
order by at desc, id limit 500;

-- name: ListLiveFirewalls :many
-- What the routers enforce: every service environment with a firewall (live configuration and Attack Mode).
select service_env_id, org_id, live, version, attack_enabled, attack_until from firewall_configs;

-- name: ListActivePersistent :many
select * from firewall_persistent where removed_at is null and ends_at > now();

-- name: InsertPersistent :exec
insert into firewall_persistent (service_env_id, org_id, type, action, rule_id, rule_name, host, ip, started_at, ends_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
on conflict (service_env_id, ip, rule_id, started_at) do nothing;

-- name: ListPersistent :many
select p.*, coalesce((
    select sum(r.w) from edge_requests r
    where r.service_env_id = p.service_env_id and r.ip = p.ip and r.ts >= p.started_at and r.ts <= least(p.ends_at, coalesce(p.removed_at, p.ends_at))
      and r.fw_action <> 'allowed'
), 0)::bigint as requests
from firewall_persistent p
where p.service_env_id = $1 and p.ends_at >= $2 and p.started_at <= $3
  and (sqlc.narg('type')::text is null or p.type = sqlc.narg('type'))
  and (sqlc.narg('action')::text is null or p.action = sqlc.narg('action'))
  and (sqlc.arg('q')::text = '' or host(p.ip) like '%' || sqlc.arg('q') || '%' or lower(p.host) like '%' || lower(sqlc.arg('q')) || '%')
order by p.started_at desc limit 500;

-- name: RemovePersistent :execrows
update firewall_persistent set removed_at = now(), ends_at = least(ends_at, now())
where service_env_id = $1 and id = $2 and removed_at is null;

-- name: PersistentExists :one
select count(*) from firewall_persistent where service_env_id = $1 and id = $2;

-- name: PruneFirewall :exec
with a as (delete from firewall_audit where at < $1)
delete from firewall_persistent where ends_at < $1;
