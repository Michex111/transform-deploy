-- +goose Up
create table users (
    id            uuid primary key default gen_random_uuid(),
    identity_sub  text not null unique,
    username      text not null default '',
    email         text,
    display_name  text not null default '',
    github_user_id bigint unique,
    created_at    timestamptz not null default now(),
    last_login_at timestamptz,
    disabled_at   timestamptz,
    constraint users_sub_len check (char_length(identity_sub) between 1 and 200)
);
create index users_email_lower_idx on users (lower(email)) where email is not null;

create table orgs (
    id         uuid primary key default gen_random_uuid(),
    slug       text not null unique,
    name       text not null,
    created_by uuid references users (id) on delete set null,
    created_at timestamptz not null default now(),
    -- the slug is part of every service hostname, so it must be a valid DNS label
    constraint orgs_slug_format check (slug ~ '^[a-z][a-z0-9-]{1,28}[a-z0-9]$' and slug !~ '--'),
    constraint orgs_name_len check (char_length(name) between 1 and 100)
);

create table members (
    org_id     uuid not null references orgs (id) on delete cascade,
    user_id    uuid not null references users (id) on delete cascade,
    role       text not null check (role in ('owner', 'admin', 'developer', 'viewer')),
    created_at timestamptz not null default now(),
    primary key (org_id, user_id)
);
create index members_user_idx on members (user_id);

create table platform_admins (
    user_id    uuid primary key references users (id) on delete cascade,
    granted_by uuid references users (id) on delete set null,
    created_at timestamptz not null default now()
);

create table sessions (
    id              uuid primary key default gen_random_uuid(),
    token_hash      bytea not null unique,
    user_id         uuid not null references users (id) on delete cascade,
    created_at      timestamptz not null default now(),
    last_seen_at    timestamptz not null default now(),
    expires_at      timestamptz not null,
    idle_expires_at timestamptz not null,
    user_agent      text not null default ''
);
create index sessions_user_idx on sessions (user_id);
create index sessions_expires_idx on sessions (expires_at);

create table audit_log (
    id            bigint generated always as identity primary key,
    org_id        uuid references orgs (id) on delete cascade,
    actor_user_id uuid references users (id) on delete set null,
    actor_kind    text not null check (actor_kind in ('user', 'api_key', 'system')),
    action        text not null,
    target_kind   text not null default '',
    target_id     text not null default '',
    metadata      jsonb not null default '{}'::jsonb,
    created_at    timestamptz not null default now()
);
create index audit_log_org_idx on audit_log (org_id, id desc);

-- +goose Down
drop table audit_log;
drop table sessions;
drop table platform_admins;
drop table members;
drop table orgs;
drop table users;
