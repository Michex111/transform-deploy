-- +goose Up
-- An organization's outgoing webhooks. The signing secret is sealed with the organization's data key (internal/secrets),
-- because the platform has to sign with it; only its last four characters are kept in the clear, to tell secrets apart.
create table webhooks (
    id          uuid primary key default gen_random_uuid(),
    org_id      uuid not null references orgs (id) on delete cascade,
    url         text not null check (url like 'https://%' and length(url) <= 2048),
    events      text[] not null check (cardinality(events) > 0),
    enabled     boolean not null default true,
    secret_enc  bytea not null,
    secret_hint text not null,
    created_by  uuid references users (id) on delete set null,
    created_at  timestamptz not null default now()
);
create index webhooks_org on webhooks (org_id, created_at);

-- One event sent (or to be sent) to one webhook. body is the exact JSON that is signed, kept as bytes so every retry
-- sends the same signature. A delivery is due while next_attempt_at is set; it is finished (delivered, or given up)
-- when it is null. at, status, ms and ok describe the last attempt; the dashboard shows attempted deliveries only.
create table webhook_deliveries (
    id              uuid primary key default gen_random_uuid(),
    webhook_id      uuid not null references webhooks (id) on delete cascade,
    org_id          uuid not null references orgs (id) on delete cascade,
    outbox_id       bigint,
    event           text not null,
    body            bytea not null,
    attempts        integer not null default 0,
    next_attempt_at timestamptz,
    at              timestamptz,
    status          integer,
    ms              integer not null default 0,
    ok              boolean not null default false,
    last_error      text,
    created_at      timestamptz not null default now()
);
create index webhook_deliveries_due on webhook_deliveries (next_attempt_at) where next_attempt_at is not null;
create index webhook_deliveries_recent on webhook_deliveries (webhook_id, at desc) where at is not null;
create index webhook_deliveries_age on webhook_deliveries (created_at);

-- +goose Down
drop table webhook_deliveries;
drop table webhooks;
