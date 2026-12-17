-- +goose Up
-- Every tenant table below carries org_id, and children reference their parent
-- through (org_id, id), so the database refuses a row that points at another
-- organization's parent.

create table git_installations (
    id              uuid primary key default gen_random_uuid(),
    org_id          uuid not null references orgs (id) on delete cascade,
    provider        text not null check (provider in ('github')),
    installation_id bigint not null,
    account_login   text not null,
    account_type    text not null default 'User',
    suspended_at    timestamptz,
    created_at      timestamptz not null default now(),
    -- one organization per installation: stops one org claiming another's installation
    unique (provider, installation_id),
    unique (org_id, id)
);

create table projects (
    id              uuid primary key default gen_random_uuid(),
    org_id          uuid not null references orgs (id) on delete cascade,
    installation_id uuid not null,
    provider        text not null default 'github' check (provider in ('github')),
    repo_id         bigint not null,
    full_name       text not null,
    default_branch  text not null default 'main',
    config_path     text not null default 'transform.yaml',
    created_at      timestamptz not null default now(),
    archived_at     timestamptz,
    unique (provider, repo_id),
    unique (org_id, id),
    foreign key (org_id, installation_id) references git_installations (org_id, id)
);

create table environments (
    id         uuid primary key default gen_random_uuid(),
    org_id     uuid not null references orgs (id) on delete cascade,
    project_id uuid not null,
    name       text not null check (name ~ '^[a-z][a-z0-9-]{0,30}$'),
    branch     text not null,
    created_at timestamptz not null default now(),
    unique (project_id, name),
    unique (project_id, branch),
    unique (project_id, id),
    unique (org_id, id),
    foreign key (org_id, project_id) references projects (org_id, id) on delete cascade
);

create table services (
    id         uuid primary key default gen_random_uuid(),
    org_id     uuid not null references orgs (id) on delete cascade,
    project_id uuid not null,
    name       text not null check (name ~ '^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$'),
    type       text not null check (type in ('container', 'static')),
    status     text not null default 'active' check (status in ('active', 'orphaned')),
    created_at timestamptz not null default now(),
    unique (project_id, name),
    unique (project_id, id),
    unique (org_id, id),
    foreign key (org_id, project_id) references projects (org_id, id) on delete cascade
);

create table service_envs (
    id                   uuid primary key default gen_random_uuid(),
    org_id               uuid not null references orgs (id) on delete cascade,
    project_id           uuid not null,
    service_id           uuid not null,
    environment_id       uuid not null,
    deployed_release_key text,
    deployed_content_key text,
    last_deployed_sha    text,
    current_build_id     uuid,
    current_deployment_id uuid,
    env_version          bigint not null default 1,
    created_at           timestamptz not null default now(),
    unique (service_id, environment_id),
    unique (org_id, id),
    -- a service and an environment can only be paired within one project
    foreign key (org_id, project_id) references projects (org_id, id) on delete cascade,
    foreign key (project_id, service_id) references services (project_id, id) on delete cascade,
    foreign key (project_id, environment_id) references environments (project_id, id) on delete cascade
);

-- +goose Down
drop table service_envs;
drop table services;
drop table environments;
drop table projects;
drop table git_installations;
