-- +goose Up
-- What the edge routers served, one row per request (internal/requestlog). Partitioned by day like runtime_logs and,
-- like it, without foreign keys: rows expire by the organization's plan (metrics_retention_days), not by cascade.
-- `w` is how many requests a row stands for: 1 as reported, more after a day is thinned to a sample.
create table edge_requests (
    id             bigint generated always as identity,
    ts             timestamptz not null,
    org_id         uuid not null,
    service_env_id uuid not null,
    w              integer not null default 1 check (w >= 1),
    host           text not null,
    path           text not null,
    route          text not null,
    method         text not null,
    status         smallint not null,
    ms             integer not null,
    ttfb_ms        integer not null default 0,
    bytes_in       bigint not null default 0,
    bytes_out      bigint not null default 0,
    cache          text not null default 'BYPASS' check (cache in ('HIT', 'MISS', 'BYPASS')),
    ip             inet,
    country        text not null default '',
    asn            integer not null default 0,
    as_name        text not null default '',
    ua             text not null default '',
    bot_name       text not null default '',
    bot_category   text not null default '',
    bot_verified   boolean not null default false,
    referrer       text not null default '',
    utm_source     text not null default '',
    utm_medium     text not null default '',
    utm_campaign   text not null default '',
    utm_term       text not null default '',
    utm_content    text not null default '',
    router         text not null default '',
    fw_action      text not null default 'allowed',
    fw_rule        text not null default ''
) partition by range (ts);
create index edge_requests_env_ts on edge_requests (service_env_id, ts);
create index edge_requests_org_ts on edge_requests (org_id, ts);

-- Which days have been thinned to a sample (Maintain does each day once).
create table edge_request_days (
    day        date primary key,
    sampled_at timestamptz
);

-- +goose Down
drop table edge_request_days;
drop table edge_requests;
