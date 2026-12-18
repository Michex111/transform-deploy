-- +goose Up
-- An edge router proves itself to the control plane with a credential of its own, not one secret shared
-- by every router: a stolen or retired router is revoked alone. Only a hash of the token is kept.
-- last_seen_at says which edges are alive, which the plan's request limits at the edge divide by.
create table edges (
    id           uuid primary key default gen_random_uuid(),
    name         text not null check (name ~ '^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$'),
    token_hash   bytea not null unique,
    token_hint   text not null,
    created_at   timestamptz not null default now(),
    last_seen_at timestamptz,
    revoked_at   timestamptz
);
-- A name can be used again once the edge that held it is revoked.
create unique index edges_live_name on edges (name) where revoked_at is null;

-- +goose Down
drop table edges;
