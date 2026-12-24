-- +goose Up
-- The signed-in person's own settings: the team the dashboard opens first, when GitHub was linked, personal access
-- tokens, invitations to teams, and which notifications they want.
alter table users
    add column default_org_id   uuid references orgs (id) on delete set null,
    add column github_linked_at timestamptz;

-- A personal access token stands for its user, either everywhere (org_id null) or in one team. Only a SHA-256 hash is
-- stored; the value is shown once.
create table personal_tokens (
    id           uuid primary key default gen_random_uuid(),
    user_id      uuid not null references users (id) on delete cascade,
    org_id       uuid references orgs (id) on delete cascade,
    name         text not null check (char_length(name) between 1 and 64),
    token_hash   bytea not null unique,
    token_hint   text not null,
    created_at   timestamptz not null default now(),
    last_used_at timestamptz,
    expires_at   timestamptz
);
create index personal_tokens_user on personal_tokens (user_id, created_at);

-- An invitation to a team for an e-mail address that has no account yet (adding a member by e-mail records one). The
-- person sees it once they sign in with that address, and accepts or declines it.
create table invites (
    id          uuid primary key default gen_random_uuid(),
    org_id      uuid not null references orgs (id) on delete cascade,
    email       text not null check (char_length(email) between 3 and 320),
    role        text not null check (role in ('viewer', 'developer', 'admin', 'owner')),
    invited_by  uuid references users (id) on delete set null,
    created_at  timestamptz not null default now(),
    answered_at timestamptz,
    accepted    boolean
);
create unique index invites_open on invites (org_id, lower(email)) where answered_at is null;
create index invites_email on invites (lower(email)) where answered_at is null;

create table notification_prefs (
    user_id    uuid primary key references users (id) on delete cascade,
    prefs      jsonb not null check (jsonb_typeof(prefs) = 'object'),
    updated_at timestamptz not null default now()
);

-- +goose Down
drop table notification_prefs;
drop table invites;
drop table personal_tokens;
alter table users drop column github_linked_at, drop column default_org_id;
