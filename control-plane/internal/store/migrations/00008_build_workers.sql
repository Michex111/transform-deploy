-- +goose Up
-- Phase 5: build workers. A build is claimed by one worker, kept alive by its
-- heartbeat, and its output is streamed to build_logs and archived at the end.

alter table builds
    add column heartbeat_at        timestamptz,
    add column cancel_requested_at timestamptz,
    add column attempts            int not null default 0,
    add column worker              text,
    add column failure             text check (failure in ('build', 'timeout', 'oom', 'disk', 'limit', 'source', 'config', 'internal')),
    add column image_size          bigint,
    add column artifact_size       bigint,
    add column log_bytes           bigint not null default 0,
    add column log_truncated       boolean not null default false;

-- Running builds are found by their heartbeat when a worker dies.
create index builds_running_idx on builds (org_id, heartbeat_at) where status = 'running';

-- Live log lines. Rows are deleted once the log is archived to blob storage.
create table build_logs (
    build_id uuid not null references builds (id) on delete cascade,
    seq      bigint not null,
    at       timestamptz not null default now(),
    stream   text not null default 'out' check (stream in ('out', 'err', 'sys')),
    line     text not null,
    primary key (build_id, seq)
);

-- +goose Down
drop table build_logs;
drop index builds_running_idx;
alter table builds
    drop column log_truncated, drop column log_bytes, drop column artifact_size, drop column image_size,
    drop column failure, drop column worker, drop column attempts,
    drop column cancel_requested_at, drop column heartbeat_at;
