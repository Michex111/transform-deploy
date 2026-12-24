-- +goose Up
-- Keys the routers and the api share, made once by whichever starts first (random bytes from the process, never
-- from SQL). 'edge' signs deployment protection's cookies, links and the members round trip (internal/protection).
create table platform_keys (
    name       text primary key,
    key        bytea not null check (length(key) >= 32),
    created_at timestamptz not null default now()
);

-- Deployment protection of an organization's non-production deployments. The password is an argon2id hash (the
-- routers check it); link_key signs shareable links and is replaced whenever links are turned back on, which revokes
-- every link made before.
create table org_protection (
    org_id          uuid primary key references orgs (id) on delete cascade,
    mode            text not null default 'off' check (mode in ('off', 'members', 'password')),
    password_hash   text,
    shareable_links boolean not null default true,
    link_key        bytea not null,
    updated_at      timestamptz not null default now(),
    check ((mode = 'password') = (password_hash is not null))
);

-- A project that does not follow its organization.
create table project_protection (
    project_id    uuid primary key references projects (id) on delete cascade,
    org_id        uuid not null references orgs (id) on delete cascade,
    mode          text not null check (mode in ('inherit', 'off', 'members', 'password')),
    password_hash text,
    updated_at    timestamptz not null default now(),
    check ((mode = 'password') = (password_hash is not null))
);

create trigger org_protection_notify after insert or update or delete on org_protection
    for each statement execute function notify_routes();
create trigger project_protection_notify after insert or update or delete on project_protection
    for each statement execute function notify_routes();

-- +goose Down
drop table project_protection;
drop table org_protection;
drop table platform_keys;
