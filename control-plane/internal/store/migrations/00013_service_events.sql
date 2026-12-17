-- +goose Up
-- One timeline per organization: what happened to projects and services, in the order it
-- happened. The id is the cursor for paging and for resuming a live stream. Rows are written in
-- the same transaction as the change they describe (see internal/events).
create table service_events (
    id             bigint generated always as identity primary key,
    org_id         uuid not null references orgs (id) on delete cascade,
    project_id     uuid,
    service_env_id uuid,
    kind           text not null check (char_length(kind) between 3 and 64),
    actor_kind     text not null check (actor_kind in ('user', 'api_key', 'system')),
    actor_id       uuid,
    payload        jsonb not null default '{}'::jsonb,
    created_at     timestamptz not null default now(),
    -- the tenant rule: a row can only point at a project or service environment of its own
    -- organization. The reference is dropped, not the event, when the target is deleted.
    foreign key (org_id, project_id) references projects (org_id, id) on delete set null (project_id),
    foreign key (org_id, service_env_id) references service_envs (org_id, id) on delete set null (service_env_id)
);
create index service_events_org_idx on service_events (org_id, id desc);
create index service_events_env_idx on service_events (service_env_id, id desc) where service_env_id is not null;
create index service_events_project_idx on service_events (project_id, id desc) where project_id is not null;

-- Replicas listen on this channel to wake live streams. The payload is the id only; the table is
-- the source of truth, so a lost notification costs a delay (streams also poll), never an event.
-- +goose StatementBegin
create function notify_service_event() returns trigger language plpgsql as $$
begin
    perform pg_notify('transform_events', new.id::text);
    return null;
end $$;
-- +goose StatementEnd

create trigger service_events_notify after insert on service_events
    for each row execute function notify_service_event();

-- +goose Down
drop trigger service_events_notify on service_events;
drop function notify_service_event();
drop table service_events;
