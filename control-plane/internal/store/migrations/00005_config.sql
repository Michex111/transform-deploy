-- +goose Up
create table env_vars (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    service_env_id uuid not null,
    key            text not null check (key ~ '^[A-Za-z_][A-Za-z0-9_]{0,127}$'),
    value_enc      bytea not null,
    is_secret      boolean not null default false,
    version        bigint not null default 1,
    created_at     timestamptz not null default now(),
    updated_at     timestamptz not null default now(),
    unique (service_env_id, key),
    foreign key (org_id, service_env_id) references service_envs (org_id, id) on delete cascade
);

create table domains (
    id                 uuid primary key default gen_random_uuid(),
    org_id             uuid not null references orgs (id) on delete cascade,
    service_env_id     uuid not null,
    hostname           text not null unique check (hostname = lower(hostname) and hostname ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$'),
    verification_token text not null,
    verified_at        timestamptz,
    created_at         timestamptz not null default now(),
    foreign key (org_id, service_env_id) references service_envs (org_id, id) on delete cascade
);

-- +goose Down
drop table domains;
drop table env_vars;
