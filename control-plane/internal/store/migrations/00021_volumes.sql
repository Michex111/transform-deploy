-- +goose Up
-- A persistent disk: a volume on one host that outlives the containers using it. A service environment has at
-- most one live volume. It stays on the host it was made on, so a service with a disk cannot move.
create table volumes (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    service_env_id uuid not null references service_envs (id) on delete cascade,
    host_id        uuid not null references hosts (id),
    -- The Docker volume's name on the host (transform-vol-<service environment id>).
    name           text not null,
    mount_path     text not null,
    -- What the plan allowed it to hold when it was last attached or resized. It only grows.
    size_bytes     bigint not null check (size_bytes > 0),
    used_bytes     bigint not null default 0 check (used_bytes >= 0),
    used_at        timestamptz,
    -- active: the data exists (mounted or not); removing: the host was told to delete it; removed: it is gone.
    status         text not null default 'active' check (status in ('active', 'removing', 'removed')),
    -- When the data is deleted. Null keeps it: set when the disk is detached or the service deleted (the retention
    -- period), or at once when a person asks for the data to be deleted. Attaching again clears it.
    delete_after   timestamptz,
    -- 0: fine; 1: nearly full (80%); 2: full. Each level is announced once.
    warn_level     integer not null default 0 check (warn_level between 0 and 2),
    remove_request text,
    created_at     timestamptz not null default now(),
    updated_at     timestamptz not null default now()
);
create unique index volumes_live_idx on volumes (service_env_id) where status <> 'removed';
create index volumes_due_idx on volumes (delete_after) where status <> 'removed' and delete_after is not null;
create index volumes_host_idx on volumes (host_id) where status <> 'removed';

-- +goose Down
drop table volumes;
