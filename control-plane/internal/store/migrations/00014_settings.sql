-- +goose Up
-- Settings are layered: transform.yaml is the base, and an organization member may override a few
-- values for one service environment. The overrides are kept as text ("run.port" -> "9001"), exactly
-- as they were typed; core/spec knows which keys exist and what they mean.
create table service_env_settings (
    service_env_id uuid primary key,
    org_id         uuid not null,
    overrides      jsonb not null default '{}' check (jsonb_typeof(overrides) = 'object'),
    version        bigint not null default 1,
    updated_by     uuid references users (id) on delete set null,
    updated_at     timestamptz not null default now(),
    foreign key (org_id, service_env_id) references service_envs (org_id, id) on delete cascade
);

-- The service as transform.yaml defined it when this environment was last resolved. Overrides are
-- checked against it, and "settings" shows its values next to the overrides.
alter table service_envs add column base_spec jsonb;

-- A push can be limited to some services of an environment: a manual deploy of one service, or the
-- re-resolve a settings edit asks for. Null means everything the branch deploys.
alter table pushes
    add column only_services    text[],
    add column only_environment text;

-- +goose Down
alter table pushes drop column only_environment, drop column only_services;
alter table service_envs drop column base_spec;
drop table service_env_settings;
