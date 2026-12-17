-- +goose Up
-- Phase 8: the edge router.

-- The address a deployment's port is published on, fixed when the deployment is placed. The router
-- sends traffic to host_ip:port, so a host whose private address changes later still has its
-- running services found where they were published.
alter table deployment_targets add column host_ip inet;

-- A hostname belongs to one service environment. "platform" names (<service>-<org>.<domain>) are
-- made by the control plane and are always verified; "custom" names are claimed by users and work
-- once the claimant has proven control of the DNS name.
alter table domains
    add column kind text not null default 'custom' check (kind in ('platform', 'custom')),
    alter column verification_token drop not null,
    add constraint domains_token_for_custom check (kind = 'platform' or verification_token is not null),
    add constraint domains_platform_verified check (kind = 'custom' or verified_at is not null);
alter table domains drop constraint domains_hostname_key;
-- Anyone may claim a name, but only one claim can be verified: the first to prove control wins, so a
-- claim on someone else's domain cannot lock the owner out.
create unique index domains_verified_hostname_idx on domains (hostname) where verified_at is not null;
create index domains_hostname_idx on domains (hostname);
create unique index domains_platform_env_idx on domains (service_env_id) where kind = 'platform';
-- A claimant claims a name once.
create unique index domains_claim_idx on domains (service_env_id, hostname);

-- The router keeps its route table in memory and reloads it when this fires (and every minute
-- regardless, because a notification can be lost). The payload is empty: a reload reads everything.
-- +goose StatementBegin
create function notify_routes() returns trigger language plpgsql as $$
begin
    perform pg_notify('transform_routes', '');
    return null;
end $$;
-- +goose StatementEnd

create trigger domains_notify after insert or update or delete on domains
    for each statement execute function notify_routes();
create trigger service_envs_notify after update of current_deployment_id on service_envs
    for each statement execute function notify_routes();
create trigger service_envs_notify_delete after delete on service_envs
    for each statement execute function notify_routes();

-- +goose Down
drop trigger service_envs_notify_delete on service_envs;
drop trigger service_envs_notify on service_envs;
drop trigger domains_notify on domains;
drop function notify_routes();
drop index domains_claim_idx;
drop index domains_platform_env_idx;
drop index domains_hostname_idx;
drop index domains_verified_hostname_idx;
delete from domains where kind = 'platform';
alter table domains add constraint domains_hostname_key unique (hostname);
alter table domains drop constraint domains_platform_verified, drop constraint domains_token_for_custom,
    alter column verification_token set not null, drop column kind;
alter table deployment_targets drop column host_ip;
