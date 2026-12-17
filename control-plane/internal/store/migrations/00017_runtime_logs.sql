-- +goose Up
-- Everything running containers wrote, shipped by their host's agent: one row per line. One partition
-- per UTC day (made on demand and ahead of time by the log store, see internal/logstore), so retention
-- is dropping a table rather than deleting rows. Rows carry the organization and service environment
-- but no foreign keys: a check per inserted line costs more than the janitor's sweep of a deleted
-- organization's leftovers, which it does the same way it expires old ones.
create extension if not exists pg_trgm;

create sequence runtime_logs_id_seq;

create table runtime_logs (
    id             bigint not null default nextval('runtime_logs_id_seq'),
    org_id         uuid not null,
    service_env_id uuid not null,
    instance       integer not null default 0,
    -- 0 stdout, 1 stderr, 2 the platform's own notes (lines that were dropped on the way)
    stream         smallint not null check (stream between 0 and 2),
    ts             timestamptz not null,
    line           text not null check (char_length(line) <= 4096)
) partition by range (ts);

-- Reading a service's history in order, and following it by id.
create index runtime_logs_env_ts on runtime_logs (service_env_id, ts, id);
create index runtime_logs_env_id on runtime_logs (service_env_id, id);
-- Searching: a substring of a line.
create index runtime_logs_line_trgm on runtime_logs using gin (line gin_trgm_ops);

-- +goose Down
drop table runtime_logs;
drop sequence runtime_logs_id_seq;
