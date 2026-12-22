-- +goose Up
-- Who last set a variable, variables a team shares with chosen projects, and hostnames that only redirect.
alter table env_vars add column updated_by uuid references users (id) on delete set null;

create table shared_env_vars (
    id         uuid primary key default gen_random_uuid(),
    org_id     uuid not null references orgs (id) on delete cascade,
    key        text not null check (key ~ '^[A-Za-z_][A-Za-z0-9_]{0,127}$'),
    value_enc  bytea not null,
    is_secret  boolean not null default false,
    projects   uuid[] not null default '{}',
    updated_by uuid references users (id) on delete set null,
    updated_at timestamptz not null default now(),
    unique (org_id, key)
);

alter table domains add column redirect_to text;

-- +goose Down
alter table domains drop column redirect_to;
drop table shared_env_vars;
alter table env_vars drop column updated_by;
