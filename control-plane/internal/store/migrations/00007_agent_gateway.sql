-- +goose Up

-- What the gateway learns about a host from its Hello.
alter table hosts
    add column agent_version   text not null default '',
    add column hostname        text not null default '',
    add column capabilities    text[] not null default '{}',
    add column cert_expires_at timestamptz;

alter table agent_sessions
    add column heartbeat_at timestamptz not null default now(),
    add column agent_version text not null default '';

-- The outbox grows a lifecycle: a command is pending until a live session takes it,
-- sent until the agent says it accepted it, accepted until it finishes. A session that
-- drops while a command is accepted interrupts it (the agent cancels what it was
-- running when the stream ends), and the deployer decides what to do about that.
alter table agent_commands drop constraint agent_commands_status_check;
update agent_commands set status = 'succeeded' where status = 'done';
alter table agent_commands
    add column kind        text not null default '',
    add column deadline    timestamptz,
    add column attempts    integer not null default 0,
    add column accepted_at timestamptz,
    add column progress    jsonb,
    add column result      jsonb,
    add column error       jsonb,
    add constraint agent_commands_status_check check (status in
        ('pending', 'sent', 'accepted', 'succeeded', 'failed', 'interrupted', 'canceled', 'expired'));
create index agent_commands_open_idx on agent_commands (host_id, id) where status in ('pending', 'sent', 'accepted');

-- Containers the host reported in its last Hello (a snapshot, replaced each time).
create table host_apps (
    host_id      uuid not null references hosts (id) on delete cascade,
    app          text not null,
    container_id text not null,
    image        text not null,
    state        text not null,
    reported_at  timestamptz not null default now(),
    primary key (host_id, app)
);

-- A short history of what happened to a host: connections and drift.
create table host_events (
    id         bigint generated always as identity primary key,
    host_id    uuid not null references hosts (id) on delete cascade,
    kind       text not null,
    detail     jsonb not null default '{}'::jsonb,
    created_at timestamptz not null default now()
);
create index host_events_host_idx on host_events (host_id, id desc);

-- +goose Down
drop table host_events;
drop table host_apps;
drop index agent_commands_open_idx;
alter table agent_commands drop constraint agent_commands_status_check;
update agent_commands set status = 'done' where status = 'succeeded';
update agent_commands set status = 'failed' where status not in ('pending', 'sent', 'done', 'failed');
alter table agent_commands
    drop column error, drop column result, drop column progress, drop column accepted_at,
    drop column attempts, drop column deadline, drop column kind,
    add constraint agent_commands_status_check check (status in ('pending', 'sent', 'done', 'failed'));
alter table agent_sessions drop column agent_version, drop column heartbeat_at;
alter table hosts drop column cert_expires_at, drop column capabilities, drop column hostname, drop column agent_version;
