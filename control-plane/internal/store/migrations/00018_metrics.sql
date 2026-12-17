-- +goose Up
-- What a service uses and what it serves, over time. Two tables, each holding several resolutions of the
-- same series told apart by `res` (seconds per point: 0 for what was measured, 60 and 3600 for the rollups
-- the janitor makes from it). A row is a point: for resources one per sample of one instance, for requests one
-- per flush of the router. No foreign keys, as for runtime_logs: the janitor expires rows by plan.
create table service_metrics (
    service_env_id uuid not null,
    org_id         uuid not null,
    instance       integer not null default 0,
    res            integer not null check (res in (0, 60, 3600)),
    ts             timestamptz not null,
    cpu_avg        double precision not null,
    cpu_max        double precision not null,
    mem_avg        bigint not null,
    mem_max        bigint not null,
    mem_limit      bigint not null default 0,
    -- counters, as the container reports them (they start over when it does): the last value of the point
    net_rx         bigint not null default 0,
    net_tx         bigint not null default 0,
    restarts       integer not null default 0,
    samples        integer not null default 1,
    primary key (service_env_id, instance, res, ts)
);
create index service_metrics_expiry on service_metrics (res, ts);

create table request_metrics (
    service_env_id uuid not null,
    org_id         uuid not null,
    res            integer not null check (res in (0, 60, 3600)),
    ts             timestamptz not null,
    c2xx           bigint not null default 0,
    c3xx           bigint not null default 0,
    c4xx           bigint not null default 0,
    c5xx           bigint not null default 0,
    -- requests per latency bucket; the bounds are in internal/metricstore (eleven buckets, the last is "slower than all")
    lat            bigint[] not null,
    bytes_in       bigint not null default 0,
    bytes_out      bigint not null default 0,
    primary key (service_env_id, res, ts)
);
create index request_metrics_expiry on request_metrics (res, ts);

-- Adds two equally long arrays element by element, for summing latency buckets.
-- +goose StatementBegin
create function bigint_array_add(a bigint[], b bigint[]) returns bigint[]
language sql immutable parallel safe as $$
    select case
        when a is null then b
        when b is null then a
        else (select array_agg(coalesce(a[i], 0) + coalesce(b[i], 0) order by i)
              from generate_series(1, greatest(coalesce(array_length(a, 1), 0), coalesce(array_length(b, 1), 0))) i)
    end
$$;
-- +goose StatementEnd
create aggregate sum_bigint_array(bigint[]) (sfunc = bigint_array_add, stype = bigint[]);

-- +goose Down
drop aggregate sum_bigint_array(bigint[]);
drop function bigint_array_add(bigint[], bigint[]);
drop table request_metrics;
drop table service_metrics;
