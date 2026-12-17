-- +goose Up
create table pushes (
    id           uuid primary key default gen_random_uuid(),
    org_id       uuid not null references orgs (id) on delete cascade,
    project_id   uuid not null,
    delivery_id  text not null unique,
    ref          text not null,
    before_sha   text not null,
    after_sha    text not null,
    pusher       text not null default '',
    head_message text not null default '',
    -- a newer seq supersedes older pushes for the same service environment
    seq          bigint generated always as identity,
    status       text not null default 'received' check (status in ('received', 'resolving', 'resolved', 'failed', 'ignored')),
    error        text,
    received_at  timestamptz not null default now(),
    unique (org_id, id),
    foreign key (org_id, project_id) references projects (org_id, id) on delete cascade
);
create index pushes_project_seq_idx on pushes (project_id, seq desc);

create table builds (
    id              uuid primary key default gen_random_uuid(),
    org_id          uuid not null references orgs (id) on delete cascade,
    service_id      uuid not null,
    content_key     text not null,
    sha             text not null,
    status          text not null default 'queued' check (status in ('queued', 'running', 'succeeded', 'failed', 'canceled')),
    image_digest    text,
    artifact_sha256 text,
    log_key         text,
    error           text,
    created_at      timestamptz not null default now(),
    started_at      timestamptz,
    finished_at     timestamptz,
    unique (org_id, id),
    foreign key (org_id, service_id) references services (org_id, id) on delete cascade,
    constraint builds_succeeded_has_artifact check (status <> 'succeeded' or image_digest is not null or artifact_sha256 is not null)
);
-- The build cache: at most one successful build per (service, content key).
create unique index builds_cache_idx on builds (service_id, content_key) where status = 'succeeded';
create index builds_service_idx on builds (service_id, created_at desc);

create table decisions (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    push_id        uuid not null,
    service_id    uuid not null,
    environment_id uuid not null,
    outcome        text not null check (outcome in ('build', 'redeploy', 'skip', 'error')),
    reason         text not null default '',
    content_key    text,
    matched_files  jsonb not null default '[]'::jsonb,
    created_at     timestamptz not null default now(),
    unique (push_id, service_id, environment_id),
    foreign key (org_id, push_id) references pushes (org_id, id) on delete cascade,
    foreign key (org_id, service_id) references services (org_id, id) on delete cascade,
    foreign key (org_id, environment_id) references environments (org_id, id) on delete cascade
);

create table deployments (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    service_env_id uuid not null,
    build_id       uuid not null,
    push_id        uuid,
    release_key    text not null,
    trigger        text not null check (trigger in ('push', 'manual', 'rollback', 'env_change')),
    status         text not null default 'pending' check (status in ('pending', 'in_progress', 'succeeded', 'failed', 'canceled', 'superseded')),
    error          text,
    created_at     timestamptz not null default now(),
    started_at     timestamptz,
    finished_at    timestamptz,
    unique (org_id, id),
    foreign key (org_id, service_env_id) references service_envs (org_id, id) on delete cascade,
    foreign key (org_id, build_id) references builds (org_id, id),
    foreign key (org_id, push_id) references pushes (org_id, id) on delete set null (push_id)
);
create index deployments_env_idx on deployments (service_env_id, created_at desc);

create table deployment_targets (
    id            uuid primary key default gen_random_uuid(),
    org_id        uuid not null references orgs (id) on delete cascade,
    deployment_id uuid not null,
    host_id       uuid not null references hosts (id),
    request_id    text not null unique,
    status        text not null default 'pending' check (status in ('pending', 'sent', 'running', 'succeeded', 'failed', 'canceled')),
    detail        text,
    created_at    timestamptz not null default now(),
    finished_at   timestamptz,
    foreign key (org_id, deployment_id) references deployments (org_id, id) on delete cascade
);

create table deployment_events (
    id            bigint generated always as identity primary key,
    org_id        uuid not null references orgs (id) on delete cascade,
    deployment_id uuid not null,
    kind          text not null,
    message       text not null default '',
    created_at    timestamptz not null default now(),
    foreign key (org_id, deployment_id) references deployments (org_id, id) on delete cascade
);
create index deployment_events_idx on deployment_events (deployment_id, id);

-- The service environment points at its current build and deployment. These are
-- added last because the tables reference each other.
alter table service_envs
    add foreign key (org_id, current_build_id) references builds (org_id, id) on delete set null (current_build_id),
    add foreign key (org_id, current_deployment_id) references deployments (org_id, id) on delete set null (current_deployment_id);

-- +goose Down
alter table service_envs
    drop constraint service_envs_org_id_current_build_id_fkey,
    drop constraint service_envs_org_id_current_deployment_id_fkey;
drop table deployment_events;
drop table deployment_targets;
drop table deployments;
drop table decisions;
drop table builds;
drop table pushes;
