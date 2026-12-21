-- +goose Up
-- What happened that an organization's webhooks may want to hear about, written in the same transaction as the change.
-- A dispatcher (Phase 31) turns each row into one delivery per subscribed webhook and marks it dispatched. Timeline
-- events of the kinds webhooks share are copied here by events.Record; the other kinds are emitted by their owners.
create table webhook_outbox (
    id             bigint generated always as identity primary key,
    org_id         uuid not null references orgs (id) on delete cascade,
    kind           text not null check (kind ~ '^[a-z_]+\.[a-z_]+$'),
    project_id     uuid,
    service_env_id uuid,
    payload        jsonb not null default '{}' check (jsonb_typeof(payload) = 'object'),
    created_at     timestamptz not null default now(),
    dispatched_at  timestamptz
);
create index webhook_outbox_pending on webhook_outbox (id) where dispatched_at is null;
create index webhook_outbox_org on webhook_outbox (org_id, created_at);

-- Mail the platform sends (invitations, failed deployments, alerts, usage warnings). With no SMTP server configured it is
-- only written here and logged, which is also what tests read.
create table mail_outbox (
    id         bigint generated always as identity primary key,
    org_id     uuid references orgs (id) on delete cascade,
    kind       text not null,
    to_addr    text not null,
    subject    text not null,
    body       text not null,
    created_at timestamptz not null default now(),
    sent_at    timestamptz,
    attempts   integer not null default 0,
    last_error text
);
create index mail_outbox_unsent on mail_outbox (id) where sent_at is null;

-- +goose Down
drop table mail_outbox;
drop table webhook_outbox;
