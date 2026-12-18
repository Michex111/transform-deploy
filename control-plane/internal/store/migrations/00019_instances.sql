-- +goose Up
-- A service environment can run several copies. Each copy is one instance (0, 1, ...) with its own
-- container on its own host port; a deployment has a target per instance.
alter table deployment_targets
    add column instance    integer not null default 0 check (instance >= 0),
    -- kept: the instance was already running this release and was not touched by the deployment; the row
    -- only records where it is, so that the deployment says where every instance of it runs.
    add column kept        boolean not null default false,
    -- draining_at: the router sends this instance no new requests while it is being replaced.
    add column draining_at timestamptz;
create unique index deployment_targets_instance_idx on deployment_targets (deployment_id, instance);

alter table port_allocations add column instance integer not null default 0 check (instance >= 0);
alter table port_allocations drop constraint port_allocations_host_id_service_env_id_key;
alter table port_allocations add unique (host_id, service_env_id, instance);

alter table service_envs add column deployed_instances integer not null default 1 check (deployed_instances >= 1);

alter table deployments drop constraint deployments_trigger_check;
alter table deployments add constraint deployments_trigger_check
    check (trigger in ('push', 'manual', 'rollback', 'env_change', 'scale'));

-- Taking an instance out of rotation (and putting it back) changes the routes.
create trigger deployment_targets_notify after update of draining_at on deployment_targets
    for each statement execute function notify_routes();

-- +goose Down
drop trigger deployment_targets_notify on deployment_targets;
alter table deployments drop constraint deployments_trigger_check;
alter table deployments add constraint deployments_trigger_check
    check (trigger in ('push', 'manual', 'rollback', 'env_change'));
alter table service_envs drop column deployed_instances;
alter table port_allocations drop constraint port_allocations_host_id_service_env_id_instance_key;
delete from port_allocations where instance > 0;
alter table port_allocations add unique (host_id, service_env_id);
alter table port_allocations drop column instance;
drop index deployment_targets_instance_idx;
alter table deployment_targets drop column draining_at, drop column kept, drop column instance;
