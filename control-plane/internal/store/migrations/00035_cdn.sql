-- +goose Up
-- The CDN of each service environment: redirects and routing rules (applied by the routers at once, no staging), the
-- history of rule changes, and cache purges. source_key is the source as redirects are matched: lowered unless the
-- redirect is case sensitive, so two redirects cannot claim the same requests.
create table cdn_redirects (
    id             uuid primary key default gen_random_uuid(),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    source         text not null check (source like '/%' and length(source) <= 2048),
    source_key     text not null,
    destination    text not null check (length(destination) <= 2048),
    status         integer not null check (status in (301, 302, 307, 308)),
    case_sensitive boolean not null default false,
    created_at     timestamptz not null default now(),
    seq            bigint not null generated always as identity
);
create unique index cdn_redirects_source on cdn_redirects (service_env_id, source_key);

create table cdn_routes (
    id             uuid primary key default gen_random_uuid(),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    position       integer not null,
    name           text not null,
    description    text not null default '',
    enabled        boolean not null default true,
    conditions     jsonb not null check (jsonb_typeof(conditions) = 'array'),
    case_sensitive boolean not null default false,
    actions        jsonb not null check (jsonb_typeof(actions) = 'array'),
    created_at     timestamptz not null default now(),
    updated_at     timestamptz not null default now()
);
create index cdn_routes_env on cdn_routes (service_env_id, position);

create table cdn_history (
    id             uuid primary key default gen_random_uuid(),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    at             timestamptz not null default now(),
    actor          text not null,
    text           text not null
);
create index cdn_history_env on cdn_history (service_env_id, at desc);

-- Purges are events: each router applies those with a seq above the last it applied.
create table cdn_purges (
    id             uuid primary key default gen_random_uuid(),
    seq            bigint not null generated always as identity,
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    at             timestamptz not null default now(),
    actor          text not null,
    kind           text not null check (kind in ('tag', 'path', 'all')),
    targets        text[] not null default '{}',
    layer          text not null check (layer in ('edge', 'origin'))
);
create index cdn_purges_env on cdn_purges (service_env_id, at desc);
create index cdn_purges_seq on cdn_purges (seq);

create trigger cdn_redirects_notify after insert or update or delete on cdn_redirects
    for each statement execute function notify_routes();
create trigger cdn_routes_notify after insert or update or delete on cdn_routes
    for each statement execute function notify_routes();
create trigger cdn_purges_notify after insert on cdn_purges
    for each statement execute function notify_routes();

-- +goose Down
drop table cdn_purges;
drop table cdn_history;
drop table cdn_routes;
drop table cdn_redirects;
