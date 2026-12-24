-- +goose Up
-- Sleep and wake: an idle container service is paused (slept_at set) and resumed by its next request or by
-- wakeServiceEnv. The routers keep a sleeping service's names and hold its requests while it wakes.
alter table service_envs add column slept_at timestamptz;

create trigger service_envs_notify_sleep after update of slept_at on service_envs
    for each statement execute function notify_routes();

-- Each wake, for the wake time series and the 24-hour numbers the instances page shows.
create table service_wakes (
    id             bigint generated always as identity primary key,
    service_env_id uuid not null references service_envs (id) on delete cascade,
    org_id         uuid not null references orgs (id) on delete cascade,
    woke_at        timestamptz not null default now(),
    ms             integer not null check (ms >= 0),
    trigger        text not null check (trigger in ('request', 'api'))
);
create index service_wakes_env on service_wakes (service_env_id, woke_at desc);

-- +goose Down
drop table service_wakes;
drop trigger service_envs_notify_sleep on service_envs;
alter table service_envs drop column slept_at;
