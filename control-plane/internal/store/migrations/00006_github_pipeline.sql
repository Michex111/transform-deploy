-- +goose Up
alter table git_installations add column deleted_at timestamptz;   -- uninstalled on GitHub
alter table users add column github_login text;                    -- display only; the id is authoritative

-- Identity columns are already NOT NULL in Postgres; saying so lets sqlc generate a plain int64.
alter table pushes alter column seq set not null;

alter table pushes
    add column source       text not null default 'webhook' check (source in ('webhook', 'import', 'manual')),
    add column check_run_id bigint,
    add column note         text;

-- A decision carries everything the build and deploy phases need, resolved at
-- the pushed commit, so they never read the repository again.
alter table decisions
    add column build_id     uuid,
    add column base_sha     text,
    add column release_key  text,
    add column artifact     text,
    add column build_spec   jsonb,
    add column runtime_spec jsonb,
    add foreign key (org_id, build_id) references builds (org_id, id) on delete set null (build_id);

alter table builds
    add column build_spec jsonb not null default '{}'::jsonb;

-- One queued or running build per (service, content key): concurrent pushes that
-- want the same build share it.
create unique index builds_inflight_idx on builds (service_id, content_key) where status in ('queued', 'running');

create index decisions_build_idx on decisions (build_id) where build_id is not null;

-- +goose Down
drop index decisions_build_idx;
drop index builds_inflight_idx;
alter table builds drop column build_spec;
alter table decisions
    drop constraint decisions_org_id_build_id_fkey,
    drop column runtime_spec, drop column build_spec, drop column artifact,
    drop column release_key, drop column base_sha, drop column build_id;
alter table pushes drop column note, drop column check_run_id, drop column source;
alter table users drop column github_login;
alter table git_installations drop column deleted_at;
