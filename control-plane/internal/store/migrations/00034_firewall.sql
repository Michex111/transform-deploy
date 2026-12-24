-- +goose Up
-- The firewall of each service environment (internal/firewall). Changes are staged in draft until published; version
-- counts publications, so a router recompiles only what changed. Attack Mode is not staged.
create table firewall_configs (
    service_env_id uuid primary key references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    live           jsonb not null check (jsonb_typeof(live) = 'object'),
    draft          jsonb not null check (jsonb_typeof(draft) = 'object'),
    draft_at       timestamptz not null default now(),
    version        bigint not null default 1,
    attack_enabled boolean not null default false,
    attack_until   timestamptz,
    updated_at     timestamptz not null default now()
);

-- What changed, in the dashboard's sentences, for the firewall's Audit Log page.
create table firewall_audit (
    id             uuid primary key default gen_random_uuid(),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    at             timestamptz not null default now(),
    actor          text not null,
    kind           text not null check (kind in ('rule', 'ip_block', 'bypass', 'bots', 'attack_mode', 'publish')),
    text           text not null
);
create index firewall_audit_env on firewall_audit (service_env_id, at desc);

-- Clients a rate limit (or a rule) keeps out for a while. A router that starts one reports it; the table is what
-- every router enforces, so removing a row ends it everywhere.
create table firewall_persistent (
    id             uuid primary key default gen_random_uuid(),
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    type           text not null check (type in ('rate_limit', 'rule')),
    action         text not null check (action in ('deny', 'challenge')),
    rule_id        text not null default '',
    rule_name      text not null default '',
    host           text not null,
    ip             inet not null,
    started_at     timestamptz not null,
    ends_at        timestamptz not null,
    removed_at     timestamptz
);
create index firewall_persistent_env on firewall_persistent (service_env_id, ends_at desc);
create unique index firewall_persistent_active on firewall_persistent (service_env_id, ip, rule_id, started_at);

create trigger firewall_configs_notify after insert or update or delete on firewall_configs
    for each statement execute function notify_routes();
create trigger firewall_persistent_notify after insert or update or delete on firewall_persistent
    for each statement execute function notify_routes();

-- +goose Down
drop table firewall_persistent;
drop table firewall_audit;
drop table firewall_configs;
