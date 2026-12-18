-- +goose Up
-- How long an organization keeps its timeline (service events) and deployment history, by plan. Older rows
-- are written to object storage and then deleted (internal/retention). A plan without the key, or with 0,
-- keeps everything: a missing key must never make a plan's history disappear.
update plans set limits = limits || '{"event_retention_days": 30}'::jsonb  where id = 'free';
update plans set limits = limits || '{"event_retention_days": 90}'::jsonb  where id = 'starter';
update plans set limits = limits || '{"event_retention_days": 365}'::jsonb where id = 'pro';

-- Where expired rows went: one row per object written to object storage by the retention job. `transform-cp
-- archive get` finds the objects to read here, since object storage cannot be listed. scope is an organization's
-- id, or "platform" for rows that belong to none. A key is written once per batch of rows; writing it again (a
-- run that was interrupted between the copy and the delete) replaces the same object and the same row.
create table archive_batches (
    id          bigint generated always as identity primary key,
    scope       text not null,
    table_name  text not null check (table_name in ('service_events', 'deployment_events', 'audit_log', 'host_events')),
    first_id    bigint not null,
    last_id     bigint not null,
    row_count   integer not null,
    oldest_at   timestamptz not null,
    newest_at   timestamptz not null,
    object_key  text not null unique,
    created_at  timestamptz not null default now()
);
create index archive_batches_lookup on archive_batches (scope, table_name, newest_at);

-- +goose Down
drop table archive_batches;
update plans set limits = limits - 'event_retention_days';
