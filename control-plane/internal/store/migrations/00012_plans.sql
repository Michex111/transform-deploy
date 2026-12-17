-- +goose Up
-- A plan is a named set of limits and feature flags. There is no billing: a platform
-- administrator assigns an organization's plan. `rank` orders plans from smallest to
-- largest, so "the lowest plan that allows X" is well defined.
create table plans (
    id         text primary key check (id ~ '^[a-z][a-z0-9_-]{0,29}$'),
    name       text not null,
    rank       integer not null unique,
    limits     jsonb not null,
    created_at timestamptz not null default now()
);

-- concurrent_builds of the free plan equals the old platform-wide default (2), so nothing changes
-- for existing organizations.
-- Limits use -1 for "unlimited". The Go type is entitlements.Limits; unknown keys are ignored
-- and missing keys read as zero (nothing allowed), so adding a limit later is safe.
insert into plans (id, name, rank, limits) values
    ('free', 'Free', 10, '{
        "max_services": 3, "max_instances": 1, "instance_types": ["free"], "shell": false,
        "disk_max_gb": 0, "log_retention_days": 1, "metrics_retention_days": 1, "concurrent_builds": 2}'),
    ('starter', 'Starter', 20, '{
        "max_services": 10, "max_instances": 2, "instance_types": ["free", "starter"], "shell": true,
        "disk_max_gb": 10, "log_retention_days": 7, "metrics_retention_days": 7, "concurrent_builds": 3}'),
    ('pro', 'Pro', 30, '{
        "max_services": -1, "max_instances": 10, "instance_types": ["free", "starter", "standard", "pro"], "shell": true,
        "disk_max_gb": 100, "log_retention_days": 30, "metrics_retention_days": 30, "concurrent_builds": 5}');

alter table orgs add column plan_id text not null default 'free' references plans (id);

-- +goose Down
alter table orgs drop column plan_id;
drop table plans;
