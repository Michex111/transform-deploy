-- +goose Up
-- Web Analytics and Speed Insights of each service environment. Analytics reads the request log; Speed Insights reads
-- the timings browsers report through the routers' beacon (/_transform/vitals), kept in web_vitals. since is when each
-- was last turned on: nothing before it is counted.
create table web_stats (
    service_env_id    uuid primary key references service_envs (id) on delete cascade,
    org_id            uuid not null references orgs (id) on delete cascade,
    analytics_enabled boolean not null default false,
    analytics_since   timestamptz,
    insights_enabled  boolean not null default false,
    insights_since    timestamptz
);

create trigger web_stats_notify after insert or update or delete on web_stats
    for each statement execute function notify_routes();

-- One page view's timings, as a browser measured them; a metric it could not measure is null.
create table web_vitals (
    org_id         uuid not null,
    service_env_id uuid not null,
    ts             timestamptz not null,
    route          text not null,
    path           text not null,
    country        text not null default '',
    device         text not null check (device in ('desktop', 'mobile')),
    nav            text not null check (nav in ('hard', 'soft')),
    fcp            double precision,
    lcp            double precision,
    inp            double precision,
    cls            double precision,
    ttfb           double precision
);
create index web_vitals_env_ts on web_vitals (service_env_id, ts desc);
create index web_vitals_org_ts on web_vitals (org_id, ts);

-- +goose Down
drop table web_vitals;
drop table web_stats;
