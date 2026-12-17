-- +goose Up
-- Phase 6: deploy orchestration and secrets.
--
-- A deployment is one attempt to make a service environment run one build's
-- artifact with one runtime configuration. At most one is in progress per
-- service environment; newer ones wait (or replace older waiting ones).

-- Per-organization data keys, wrapped by a key encryption key the control plane
-- holds (CP_SECRETS_KEYS). key_id says which one, so keys can be rotated.
create table org_keys (
    org_id     uuid primary key references orgs (id) on delete cascade,
    key_id     text  not null,
    wrapped    bytea not null,
    created_at timestamptz not null default now()
);

alter table environments add column host_selector jsonb not null default '{}'::jsonb
    check (jsonb_typeof(host_selector) = 'object');

alter table pushes add column force boolean not null default false;

alter table deployments drop constraint deployments_status_check;
alter table deployments
    add column decision_id         uuid references decisions (id) on delete set null,
    add column sha                 text not null default '',
    add column artifact            text not null default '',
    add column runtime_spec        jsonb not null default '{}'::jsonb,
    add column service_type        text not null default 'container' check (service_type in ('container', 'static')),
    add column env_version         bigint not null default 0,
    add column push_seq            bigint,
    add column force               boolean not null default false,
    add column requested_by        uuid references users (id) on delete set null,
    add column cancel_requested_at timestamptz,
    add column attempts            int not null default 0,
    add column provider_id         bigint,
    add constraint deployments_status_check check (status in
        ('pending', 'in_progress', 'succeeded', 'failed', 'canceled', 'superseded', 'skipped'));

create unique index deployments_decision_idx on deployments (decision_id) where decision_id is not null;
create unique index deployments_active_idx on deployments (service_env_id) where status = 'in_progress';
create index deployments_pending_idx on deployments (service_env_id, created_at) where status = 'pending';

alter table deployment_targets
    add column app       text,
    add column port      integer,
    add column log_tail  text,
    add column error_code text;


-- +goose Down
alter table deployment_targets drop column error_code, drop column log_tail, drop column port, drop column app;
drop index deployments_pending_idx;
drop index deployments_active_idx;
drop index deployments_decision_idx;
update deployments set status = 'canceled' where status = 'skipped';
alter table deployments drop constraint deployments_status_check;
alter table deployments
    drop column provider_id, drop column attempts, drop column cancel_requested_at, drop column requested_by, drop column force,
    drop column push_seq, drop column env_version, drop column service_type, drop column runtime_spec,
    drop column artifact, drop column sha, drop column decision_id,
    add constraint deployments_status_check check (status in
        ('pending', 'in_progress', 'succeeded', 'failed', 'canceled', 'superseded'));
alter table pushes drop column force;
alter table environments drop column host_selector;
drop table org_keys;
