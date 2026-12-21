-- name: InsertSandbox :one
insert into sandboxes (id, org_id, name, runtime, image, vcpu, memory_gb, timeout_min, created_by, expires_at, repo_url, ref, snapshot_id, ports, env, host_id, host_ip, start_request)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
returning *;

-- name: PlaceSandbox :one
update sandboxes set host_id = $2, host_ip = $3, start_request = $4 where id = $1 returning *;

-- name: ListPendingSnapshots :many
select * from sandbox_snapshots where status = 'pending' order by created_at limit 100;

-- name: ListSandboxes :many
select sqlc.embed(s), coalesce(nullif(u.display_name, ''), u.username, '')::text as creator
from sandboxes s left join users u on u.id = s.created_by
where s.org_id = $1
order by s.created_at desc, s.id;

-- name: GetSandbox :one
select sqlc.embed(s), coalesce(nullif(u.display_name, ''), u.username, '')::text as creator
from sandboxes s left join users u on u.id = s.created_by
where s.org_id = $1 and s.id = $2;

-- name: GetSandboxByID :one
select * from sandboxes where id = $1;

-- name: LockSandbox :one
select * from sandboxes where org_id = $1 and id = $2 for update;

-- name: CountRunningSandboxes :one
-- Running and not yet past their time: what the plan's limit counts.
select count(*)::int from sandboxes where org_id = $1 and status = 'running' and expires_at > now();

-- name: LockOrgSandboxes :exec
select pg_advisory_xact_lock(hashtextextended('sandboxes:' || $1::text, 0));

-- name: SandboxNameRunning :one
select exists (select 1 from sandboxes where org_id = $1 and lower(name) = lower($2::text) and status = 'running' and expires_at > now())::bool;

-- name: StopSandbox :one
-- Marks a running sandbox stopped. No row when it was not running. Its ports are freed with FreeSandboxPorts.
update sandboxes set status = 'stopped', stopped_reason = $3, stopped_at = least(now(), expires_at)
where org_id = $1 and id = $2 and status = 'running'
returning *;

-- name: FreeSandboxPorts :exec
delete from sandbox_ports where sandbox_id = $1;

-- name: ListExpiredSandboxes :many
select * from sandboxes where status = 'running' and expires_at <= now() order by expires_at limit 100;

-- name: DeleteSandbox :exec
delete from sandboxes where org_id = $1 and id = $2;

-- name: SetSandboxEnv :one
update sandboxes set env = $3 where org_id = $1 and id = $2 returning *;

-- name: ExtendSandbox :one
update sandboxes set expires_at = expires_at + make_interval(mins => sqlc.arg('minutes')::int), timeout_min = timeout_min + sqlc.arg('minutes')::int
where org_id = $1 and id = $2 and status = 'running' and expires_at > now()
returning *;

-- name: MarkSandboxReady :one
-- The first caller to see the start succeed does what follows (the clone); everyone else gets no row.
update sandboxes set ready_at = now() where id = $1 and ready_at is null and status = 'running' returning *;

-- name: ListStartingSandboxes :many
select * from sandboxes where status = 'running' and ready_at is null and start_request is not null order by created_at limit 100;

-- name: InsertSandboxLog :exec
insert into sandbox_logs (sandbox_id, stream, text) values ($1, $2, $3);

-- name: ListSandboxLogs :many
select t, stream, text from sandbox_logs where sandbox_id = $1 order by id limit $2;

-- name: AllocateSandboxPort :one
-- The lowest port of the range that no service and no sandbox holds on the host. Run under LockHostPorts.
insert into sandbox_ports (host_id, port, sandbox_id, container_port)
select $1, p, $2, sqlc.arg('container_port')::int from generate_series(sqlc.arg('min')::int, sqlc.arg('max')::int) as p
where not exists (select 1 from port_allocations a where a.host_id = $1 and a.port = p)
  and not exists (select 1 from sandbox_ports s where s.host_id = $1 and s.port = p)
order by p
limit 1
returning *;

-- name: ListSandboxPorts :many
select * from sandbox_ports where sandbox_id = $1 order by container_port;

-- name: ListSandboxReservations :many
-- What running sandboxes hold on each host, for placement.
select host_id, vcpu, memory_gb from sandboxes where status = 'running' and host_id is not null;

-- name: ListSandboxRoutes :many
-- Every port of every running, started sandbox, for the routers.
select s.id, s.org_id, o.slug as org_slug, s.host_ip, p.port as host_port, p.container_port,
       (o.suspended_at is not null)::bool as org_suspended
from sandboxes s
join sandbox_ports p on p.sandbox_id = s.id
join orgs o on o.id = s.org_id
where s.status = 'running' and s.ready_at is not null and s.host_ip is not null and s.expires_at > now() and o.deleting_at is null;

-- name: RecordSandboxMetrics :exec
-- A host's reading of a sandbox's container: CPU in percent of a core since the last one, and the network counters.
update sandboxes set
    cpu_seconds = cpu_seconds + case when metrics_at is null then 0
        else sqlc.arg('cpu_pct')::float8 / 100 * least(extract(epoch from now() - metrics_at), 120) end,
    transfer_in = greatest(transfer_in, sqlc.arg('rx')::bigint),
    transfer_out = greatest(transfer_out, sqlc.arg('tx')::bigint),
    metrics_at = now()
where host_id = $1 and status = 'running' and replace(id::text, '-', '') = sqlc.arg('hex')::text;

-- name: InsertSandboxLogOnHost :exec
-- A line about a sandbox from its host: only one that runs there.
insert into sandbox_logs (sandbox_id, stream, text)
select id, $3, $4 from sandboxes where host_id = $1 and status = 'running' and replace(id::text, '-', '') = $2::text;

-- name: ListRunningSandboxesOnHost :many
select id from sandboxes where host_id = $1 and status = 'running';

-- name: ListSandboxUsage :many
-- Sandboxes that existed in [from, to).
select id, name, status, stopped_at, expires_at, created_at, cpu_seconds, memory_gb, transfer_in, transfer_out
from sandboxes
where org_id = $1 and created_at < sqlc.arg('to')::timestamptz
  and (status = 'running' or coalesce(stopped_at, expires_at) >= sqlc.arg('from')::timestamptz)
order by created_at;

-- name: InsertSnapshot :one
insert into sandbox_snapshots (id, org_id, name, sandbox_id, sandbox_name, runtime, vcpu, memory_gb, image)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
returning *;

-- name: FinishSnapshot :one
update sandbox_snapshots set status = $2, digest = $3, size_bytes = $4 where id = $1 returning *;

-- name: ListSnapshots :many
select * from sandbox_snapshots where org_id = $1 and status <> 'failed' order by created_at desc, id;

-- name: GetSnapshot :one
select * from sandbox_snapshots where org_id = $1 and id = $2;

-- name: DeleteSnapshot :one
delete from sandbox_snapshots where org_id = $1 and id = $2 returning *;

-- name: InsertSandboxShellTicket :exec
insert into shell_tickets (org_id, sandbox_id, user_id, credential, token_hash, expires_at)
values ($1, $2, $3, $4, $5, $6);
