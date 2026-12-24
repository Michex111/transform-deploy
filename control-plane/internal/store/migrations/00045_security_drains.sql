-- +goose Up
-- Team security rules, and places a team has its runtime logs sent to.
alter table orgs add column require_verified_commits boolean not null default false,
    add column tokens_revoked_at timestamptz;

create table log_drains (
    id           uuid primary key default gen_random_uuid(),
    org_id       uuid not null references orgs (id) on delete cascade,
    url          text not null check (url like 'https://%' and length(url) <= 2048),
    secret_enc   bytea not null,
    secret_hint  text not null,
    -- empty: every project
    projects     uuid[] not null default '{}',
    -- the runtime_logs id sent up to
    cursor       bigint not null default 0,
    last_sent_at timestamptz,
    last_error   text,
    created_at   timestamptz not null default now()
);
create index log_drains_org on log_drains (org_id, created_at);

-- +goose Down
drop table log_drains;
alter table orgs drop column tokens_revoked_at, drop column require_verified_commits;
