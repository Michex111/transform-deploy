-- name: CreateHost :one
insert into hosts (agent_id, name, labels, cert_fingerprint, cert_expires_at)
values ($1, $2, $3, $4, $5)
returning *;

-- name: GetHost :one
select * from hosts where id = $1;

-- name: GetHostByAgentID :one
select * from hosts where agent_id = $1;

-- name: GetHostByName :one
select * from hosts where name = $1;

-- name: ListHosts :many
select * from hosts order by name;

-- name: SetHostCert :one
-- Issuing a new certificate revokes the old one: only the pinned fingerprint is accepted.
update hosts set cert_fingerprint = $2, cert_expires_at = $3 where id = $1 returning *;

-- name: SetHostDisabled :one
-- Disabled hosts are refused at connect time; enabling returns them to pending until they connect.
update hosts
set status = case when $2::boolean then 'disabled' else 'pending' end
where id = $1
returning *;

-- name: MarkHostOnline :exec
update hosts
set status = 'online', last_seen_at = now(), agent_version = $2, hostname = $3, capabilities = $4
where id = $1 and status <> 'disabled';

-- name: MarkHostOffline :exec
update hosts set status = 'offline' where id = $1 and status = 'online';

-- name: SetHostResources :exec
update hosts set mem_total = $2 where id = $1 and not ('mem_total' = any(overridden));

-- name: ApplyHostReport :exec
-- What the agent says about its machine. A fact the agent does not know (null) and a field an
-- administrator set by hand both stay as they are.
update hosts set
    cpus       = case when 'cpus' = any(overridden) or sqlc.narg('cpus')::integer is null then cpus else sqlc.narg('cpus')::integer end,
    mem_total  = case when 'mem_total' = any(overridden) or sqlc.narg('mem_total')::bigint is null then mem_total else sqlc.narg('mem_total')::bigint end,
    private_ip = case when 'private_ip' = any(overridden) or sqlc.narg('private_ip')::inet is null then private_ip else sqlc.narg('private_ip')::inet end,
    labels     = case when 'labels' = any(overridden) or sqlc.narg('labels')::jsonb is null then labels else sqlc.narg('labels')::jsonb end
where id = sqlc.arg('id');

-- name: TouchHostSeen :exec
update hosts set last_seen_at = now() where id = $1;

-- name: LockAgentSession :one
-- The host's current session, locked, so a replacement can tell who it replaced.
select * from agent_sessions where host_id = $1 for update;

-- name: UpsertAgentSession :exec
insert into agent_sessions (host_id, session_id, replica_addr, agent_version)
values ($1, $2, $3, $4)
on conflict (host_id) do update
    set session_id = excluded.session_id, replica_addr = excluded.replica_addr,
        agent_version = excluded.agent_version, connected_at = now(), heartbeat_at = now();

-- name: TouchAgentSession :execrows
-- Zero rows means the session was replaced or reaped, or the host was disabled: the caller must hang up.
update agent_sessions s set heartbeat_at = now()
from hosts h
where s.host_id = $1 and s.session_id = $2 and h.id = s.host_id and h.status <> 'disabled';

-- name: DeleteAgentSession :execrows
delete from agent_sessions where host_id = $1 and session_id = $2;

-- name: GetAgentSession :one
select * from agent_sessions where host_id = $1;

-- name: ReapStaleSessions :many
-- Sessions whose replica stopped refreshing them (it crashed or lost the database).
delete from agent_sessions where heartbeat_at < $1 returning host_id, session_id;

-- name: InsertCommand :one
insert into agent_commands (host_id, request_id, kind, payload, deadline)
values ($1, $2, $3, $4, $5)
returning *;

-- name: GetCommand :one
select * from agent_commands where request_id = $1;

-- name: ListCommandsForHost :many
select * from agent_commands where host_id = $1 order by id desc limit $2;

-- name: DeliverPending :many
-- Takes pending commands for sending. skip locked keeps two deliverers from sending one twice.
update agent_commands set status = 'sent', sent_at = now(), attempts = attempts + 1
where id in (
    select c.id from agent_commands c
    where c.host_id = $1 and c.status = 'pending' and (c.deadline is null or c.deadline > now())
    order by c.id for update skip locked
)
returning *;

-- name: Redeliver :many
-- On reconnect: whatever was sent but never accepted goes again (the agent drops what it
-- was told once the stream ends), together with anything still pending.
update agent_commands set status = 'sent', sent_at = now(), attempts = attempts + 1
where id in (
    select c.id from agent_commands c
    where c.host_id = $1 and c.status in ('pending', 'sent') and (c.deadline is null or c.deadline > now())
    order by c.id for update skip locked
)
returning *;

-- name: ExpireCommands :many
update agent_commands set status = 'expired', done_at = now(), payload = ''::bytea
where status = 'pending' and deadline is not null and deadline <= now()
returning *;

-- name: MarkCommandAccepted :one
update agent_commands set status = 'accepted', accepted_at = now()
where host_id = $1 and request_id = $2 and status = 'sent'
returning *;

-- name: SetCommandProgress :one
update agent_commands set progress = $3
where host_id = $1 and request_id = $2 and status in ('sent', 'accepted')
returning *;

-- name: CompleteCommand :one
-- Only the host the command belongs to can complete it, and only once.
update agent_commands
set status = $3, result = $4, error = $5, done_at = now(), payload = ''::bytea
where host_id = $1 and request_id = $2 and status in ('sent', 'accepted')
returning *;

-- name: InterruptAccepted :many
update agent_commands
set status = 'interrupted', done_at = now(), payload = ''::bytea,
    error = jsonb_build_object('code', 'INTERRUPTED', 'message', 'the connection to the host was lost while the command was running')
where host_id = $1 and status = 'accepted'
returning *;

-- name: CancelPendingCommand :one
update agent_commands set status = 'canceled', done_at = now(), payload = ''::bytea
where request_id = $1 and status = 'pending'
returning *;

-- name: InsertHostApps :exec
-- $2 is a JSON array of {app, container_id, image, state}.
insert into host_apps (host_id, app, container_id, image, state)
select $1, a.app, a.container_id, a.image, a.state
from jsonb_to_recordset($2::jsonb) as a(app text, container_id text, image text, state text);

-- name: ClearHostApps :exec
delete from host_apps where host_id = $1;

-- name: ListHostApps :many
select * from host_apps where host_id = $1 order by app;

-- name: ExpectedApps :many
-- What the control plane believes runs on the host (a port allocation is made at deploy time): one app
-- per instance.
select service_env_id, instance from port_allocations where host_id = $1;

-- name: FindServiceEnvOnHost :one
-- The service environment an agent's app name (s-, the first 12 hex digits of its id, and for an instance after
-- the first -N) refers to,
-- but only when that environment has a port on this host: an agent cannot speak for another host's.
select se.id, se.org_id, se.project_id
from service_envs se
join port_allocations pa on pa.service_env_id = se.id
where pa.host_id = $1 and left(replace(se.id::text, '-', ''), 12) = $2::text and pa.instance = $3::int;

-- name: ListHostServiceEnvs :many
-- The service environments that hold a port on a host, with their organizations.
select se.id, se.org_id, pa.instance from service_envs se join port_allocations pa on pa.service_env_id = se.id where pa.host_id = $1;

-- name: InsertHostEvent :exec
insert into host_events (host_id, kind, detail) values ($1, $2, $3);

-- name: ListHostEvents :many
select * from host_events where host_id = $1 order by id desc limit $2;

-- name: InsertHostMetrics :exec
insert into host_metrics (host_id, collected_at, payload) values ($1, $2, $3)
on conflict (host_id, collected_at) do nothing;

-- name: LatestHostMetrics :one
select * from host_metrics where host_id = $1 order by collected_at desc limit 1;

-- name: PruneHostMetrics :execrows
delete from host_metrics where collected_at < $1;

-- name: OfflineOrphanedHosts :many
-- Hosts marked online whose session row is gone (a replica died, or it was reaped).
update hosts set status = 'offline'
where status = 'online' and not exists (select 1 from agent_sessions s where s.host_id = hosts.id)
returning id;
