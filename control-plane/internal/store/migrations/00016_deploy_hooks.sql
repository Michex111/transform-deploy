-- +goose Up
-- A deploy hook is a secret address that starts a deploy of one environment when it is called (from a CI
-- system, a script). Only a hash of the token is kept, so the address cannot be shown again after it is made.
create table deploy_hooks (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    project_id     uuid not null,
    environment_id uuid not null,
    name           text not null check (char_length(name) between 1 and 60),
    token_hash     bytea not null unique,
    token_hint     text not null,
    created_by     uuid references users (id) on delete set null,
    created_at     timestamptz not null default now(),
    last_used_at   timestamptz,
    revoked_at     timestamptz,
    foreign key (org_id, project_id) references projects (org_id, id) on delete cascade,
    foreign key (project_id, environment_id) references environments (project_id, id) on delete cascade
);
create index deploy_hooks_project on deploy_hooks (project_id) where revoked_at is null;

-- +goose Down
drop table deploy_hooks;
