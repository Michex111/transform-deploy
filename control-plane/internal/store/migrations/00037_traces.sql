-- +goose Up
-- Spans apps send over OTLP/HTTP (internal/traces), one row each, without foreign keys like the request log: rows
-- expire by the organization's metrics retention. Attributes are flattened to strings.
create table spans (
    org_id         uuid not null,
    service_env_id uuid not null,
    trace_id       text not null check (trace_id ~ '^[0-9a-f]{32}$'),
    span_id        text not null check (span_id ~ '^[0-9a-f]{16}$'),
    parent_id      text,
    name           text not null,
    service        text not null,
    kind           text not null check (kind in ('server', 'client', 'internal', 'producer', 'consumer')),
    status         text not null check (status in ('ok', 'error')),
    start_ms       bigint not null,
    duration_ms    double precision not null,
    attributes     jsonb not null default '{}',
    received_at    timestamptz not null default now(),
    primary key (service_env_id, trace_id, span_id)
);
create index spans_env_start on spans (service_env_id, start_ms desc);
create index spans_org_start on spans (org_id, start_ms);

-- +goose Down
drop table spans;
