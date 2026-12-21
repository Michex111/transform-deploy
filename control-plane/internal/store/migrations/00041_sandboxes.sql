-- +goose Up
-- Sandboxes: short-lived, hardened containers for code nobody has reviewed yet, started on a host through its agent.
-- A sandbox runs until it is stopped or its time is up; a stopped one is kept (its record and log) until deleted.
create table sandboxes (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    name           text not null check (name ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$'),
    runtime        text not null,
    image          text not null,
    vcpu           integer not null check (vcpu between 1 and 64),
    memory_gb      integer not null check (memory_gb between 1 and 256),
    timeout_min    integer not null check (timeout_min > 0),
    status         text not null default 'running' check (status in ('running', 'stopped')),
    stopped_reason text check (stopped_reason in ('requested', 'timeout', 'failed')),
    created_at     timestamptz not null default now(),
    created_by     uuid references users (id) on delete set null,
    expires_at     timestamptz not null,
    stopped_at     timestamptz,
    repo_url       text,
    ref            text,
    snapshot_id    uuid,
    ports          integer[] not null default '{}',
    -- [{"key","value"|"sealed","secret"}]: a secret's value is sealed with the organization's data key.
    env            jsonb not null default '[]',
    -- Where it runs: its host, and the agent command that started it.
    host_id        uuid references hosts (id) on delete set null,
    host_ip        inet,
    start_request  text,
    ready_at       timestamptz,
    -- What it used, from the host's metrics reports.
    cpu_seconds    double precision not null default 0,
    transfer_in    bigint not null default 0,
    transfer_out   bigint not null default 0,
    metrics_at     timestamptz
);
create index sandboxes_org on sandboxes (org_id, created_at desc);
create index sandboxes_running on sandboxes (expires_at) where status = 'running';
create unique index sandboxes_running_name on sandboxes (org_id, lower(name)) where status = 'running';

-- The host ports a running sandbox's ports are published on. Services and sandboxes share a host's range.
create table sandbox_ports (
    host_id        uuid not null references hosts (id) on delete cascade,
    port           integer not null check (port between 1024 and 65535),
    sandbox_id     uuid not null references sandboxes (id) on delete cascade,
    container_port integer not null check (container_port between 1 and 65535),
    primary key (host_id, port),
    unique (sandbox_id, container_port)
);

-- What happened in a sandbox: the platform's own lines (created, cloned, ready, stopped) and what its start printed.
create table sandbox_logs (
    id         bigint generated always as identity primary key,
    sandbox_id uuid not null references sandboxes (id) on delete cascade,
    t          timestamptz not null default now(),
    stream     text not null check (stream in ('stdout', 'stderr')),
    text       text not null
);
create index sandbox_logs_sandbox on sandbox_logs (sandbox_id, id);

-- A sandbox's filesystem, kept in the platform registry so that a later sandbox can start from it.
create table sandbox_snapshots (
    id           uuid primary key default gen_random_uuid(),
    org_id       uuid not null references orgs (id) on delete cascade,
    name         text not null check (name ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$'),
    sandbox_id   uuid not null,
    sandbox_name text not null,
    runtime      text not null,
    vcpu         integer not null,
    memory_gb    integer not null,
    -- registry/repository:tag, and the digest the registry stored.
    image        text not null,
    digest       text,
    size_bytes   bigint not null default 0,
    status       text not null default 'pending' check (status in ('pending', 'ready', 'failed')),
    created_at   timestamptz not null default now()
);
create index sandbox_snapshots_org on sandbox_snapshots (org_id, created_at desc);

-- A shell ticket is for a service environment's instance or for a sandbox.
alter table shell_tickets alter column service_env_id drop not null;
alter table shell_tickets add column sandbox_id uuid references sandboxes (id) on delete cascade;
alter table shell_tickets add constraint shell_tickets_target check ((service_env_id is null) <> (sandbox_id is null));

-- The routers answer <id>-<port>.<sandbox domain> for a running sandbox's ports.
create trigger sandboxes_notify after insert or update of status, ready_at, host_ip or delete on sandboxes
    for each statement execute function notify_routes();

-- +goose Down
drop trigger sandboxes_notify on sandboxes;
delete from shell_tickets where sandbox_id is not null;
alter table shell_tickets drop constraint shell_tickets_target;
alter table shell_tickets drop column sandbox_id;
alter table shell_tickets alter column service_env_id set not null;
drop table sandbox_snapshots;
drop table sandbox_logs;
drop table sandbox_ports;
drop table sandboxes;
