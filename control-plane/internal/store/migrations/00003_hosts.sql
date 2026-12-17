-- +goose Up
-- Hosts belong to the platform, not to an organization.

create table hosts (
    id               uuid primary key default gen_random_uuid(),
    agent_id         text not null unique check (agent_id ~ '^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$'),
    name             text not null unique,
    labels           jsonb not null default '{}'::jsonb,
    cpus             integer,
    mem_total        bigint,
    private_ip       inet,
    cert_fingerprint text,
    status           text not null default 'pending' check (status in ('pending', 'online', 'offline', 'disabled')),
    last_seen_at     timestamptz,
    created_at       timestamptz not null default now()
);

create table agent_sessions (
    host_id      uuid primary key references hosts (id) on delete cascade,
    session_id   uuid not null,
    replica_addr text not null,
    connected_at timestamptz not null default now()
);

-- Durable outbox: a command survives a disconnect and is resent on reconnect.
create table agent_commands (
    id         bigint generated always as identity primary key,
    host_id    uuid not null references hosts (id) on delete cascade,
    request_id text not null unique,
    payload    bytea not null,
    status     text not null default 'pending' check (status in ('pending', 'sent', 'done', 'failed')),
    created_at timestamptz not null default now(),
    sent_at    timestamptz,
    done_at    timestamptz
);
create index agent_commands_host_idx on agent_commands (host_id, status, id);

create table port_allocations (
    host_id        uuid not null references hosts (id) on delete cascade,
    port           integer not null check (port between 1024 and 65535),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    created_at     timestamptz not null default now(),
    primary key (host_id, port),
    unique (host_id, service_env_id)
);

create table host_metrics (
    host_id      uuid not null references hosts (id) on delete cascade,
    collected_at timestamptz not null,
    payload      jsonb not null,
    primary key (host_id, collected_at)
);

-- +goose Down
drop table host_metrics;
drop table port_allocations;
drop table agent_commands;
drop table agent_sessions;
drop table hosts;
