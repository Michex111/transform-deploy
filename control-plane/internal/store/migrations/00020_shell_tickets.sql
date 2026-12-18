-- +goose Up
-- A shell is opened in two steps: an authenticated request asks for a ticket, then the terminal connection (which a
-- browser cannot give credentials of its own) presents it once. Only the hash of a ticket is stored.
create table shell_tickets (
    id             uuid primary key default gen_random_uuid(),
    org_id         uuid not null references orgs (id) on delete cascade,
    service_env_id uuid not null references service_envs (id) on delete cascade,
    user_id        uuid not null references users (id) on delete cascade,
    -- The credential that asked: the session or the API key. The connection must come from the same one.
    credential     text not null,
    instance       integer not null default 0 check (instance >= 0),
    token_hash     bytea not null unique,
    created_at     timestamptz not null default now(),
    expires_at     timestamptz not null,
    used_at        timestamptz
);
create index shell_tickets_expiry_idx on shell_tickets (expires_at);

-- +goose Down
drop table shell_tickets;
