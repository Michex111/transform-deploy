-- +goose Up
-- An environment can hold its branch's pushes back until somebody deploys by hand.
alter table environments add column auto_deploy boolean not null default true;

-- A service in one environment can be suspended (stopped, answering 503, refusing deployments) or
-- deleted (stopped and hidden, never resurrected by a push) and later brought back. Nothing is
-- removed: history, builds, settings, variables and the names it was served on all stay.
alter table service_envs
    add column suspended_at timestamptz,
    add column deleted_at   timestamptz;

drop trigger service_envs_notify on service_envs;
create trigger service_envs_notify after update of current_deployment_id, suspended_at, deleted_at on service_envs
    for each statement execute function notify_routes();

-- +goose Down
drop trigger service_envs_notify on service_envs;
create trigger service_envs_notify after update of current_deployment_id on service_envs
    for each statement execute function notify_routes();
alter table service_envs drop column deleted_at, drop column suspended_at;
alter table environments drop column auto_deploy;
