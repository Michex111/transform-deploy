-- +goose Up
-- Saved queries (notebooks) and alert rules of an organization's observability.
create table notebooks (
    id         uuid primary key default gen_random_uuid(),
    org_id     uuid not null references orgs (id) on delete cascade,
    name       text not null check (length(name) between 1 and 80),
    created_by text not null,
    cells      jsonb not null default '[]' check (jsonb_typeof(cells) = 'array'),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
create index notebooks_org on notebooks (org_id, created_at desc);

-- An alert watches a query over its last window_min minutes; the alert task checks every enabled one each minute and
-- records alert.fired when it starts firing (and alert.resolved, for webhooks, when it stops).
create table alerts (
    id              uuid primary key default gen_random_uuid(),
    org_id          uuid not null references orgs (id) on delete cascade,
    name            text not null check (length(name) between 1 and 80),
    query           jsonb not null check (jsonb_typeof(query) = 'object'),
    window_min      integer not null check (window_min between 1 and 1440),
    op              text not null check (op in ('gt', 'lt')),
    threshold       double precision not null,
    enabled         boolean not null default true,
    state           text not null default 'ok' check (state in ('ok', 'firing', 'disabled')),
    value           double precision,
    last_fired_at   timestamptz,
    last_checked_at timestamptz,
    created_at      timestamptz not null default now()
);
create index alerts_org on alerts (org_id, created_at desc);

-- +goose Down
drop table alerts;
drop table notebooks;
