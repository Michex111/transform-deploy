-- +goose Up
-- Blob stores: an organization's object storage. The bytes are in the platform's object storage under
-- blob-stores/<store id>/; this database is the index (blob_objects), the credentials and the usage counters.
create table blob_stores (
    id               uuid primary key default gen_random_uuid(),
    org_id           uuid not null references orgs (id) on delete cascade,
    name             text not null check (name ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$'),
    region           text not null,
    access           text not null check (access in ('private', 'public')),
    created_at       timestamptz not null default now(),
    token_rotated_at timestamptz
);
create unique index blob_stores_name on blob_stores (org_id, lower(name));

create table blob_objects (
    store_id     uuid not null references blob_stores (id) on delete cascade,
    pathname     text not null check (length(pathname) between 1 and 1024),
    size         bigint not null check (size >= 0),
    content_type text not null,
    uploaded_at  timestamptz not null default now(),
    primary key (store_id, pathname)
);

-- A store connected to a project writes variables into its services (in the listed environments).
create table blob_connections (
    id           uuid primary key default gen_random_uuid(),
    store_id     uuid not null references blob_stores (id) on delete cascade,
    org_id       uuid not null references orgs (id) on delete cascade,
    project_id   uuid not null references projects (id) on delete cascade,
    prefix       text not null check (prefix ~ '^[A-Z][A-Z0-9_]{0,31}$'),
    environments text[] not null,
    token        boolean not null,
    token_kind   text not null check (token_kind in ('read_write', 'read_only')),
    s3           boolean not null,
    created_at   timestamptz not null default now(),
    unique (store_id, project_id)
);

-- Tokens for the blob API (trf_blob_rw_/trf_blob_ro_), kept as hashes.
create table blob_tokens (
    id            uuid primary key default gen_random_uuid(),
    store_id      uuid not null references blob_stores (id) on delete cascade,
    org_id        uuid not null references orgs (id) on delete cascade,
    name          text not null,
    kind          text not null check (kind in ('read_write', 'read_only')),
    token_hash    bytea not null unique,
    hint          text not null,
    created_at    timestamptz not null default now(),
    expires_at    timestamptz,
    last_used_at  timestamptz,
    revoked_at    timestamptz,
    connection_id uuid references blob_connections (id) on delete set null
);

-- S3 access keys. The secret is sealed with the organization's data key: SigV4 needs it to check a signature.
create table blob_keys (
    id            uuid primary key default gen_random_uuid(),
    store_id      uuid not null references blob_stores (id) on delete cascade,
    org_id        uuid not null references orgs (id) on delete cascade,
    name          text not null,
    access_key_id text not null unique,
    secret_enc    bytea not null,
    hint          text not null,
    created_at    timestamptz not null default now(),
    last_used_at  timestamptz,
    revoked_at    timestamptz,
    connection_id uuid references blob_connections (id) on delete set null
);

-- Operations and transfer by hour (simple: reads and lists; advanced: writes and deletes).
create table blob_usage (
    store_id     uuid not null references blob_stores (id) on delete cascade,
    org_id       uuid not null,
    hour         timestamptz not null,
    simple       bigint not null default 0,
    advanced     bigint not null default 0,
    transfer_in  bigint not null default 0,
    transfer_out bigint not null default 0,
    primary key (store_id, hour)
);
create index blob_usage_org on blob_usage (org_id, hour);

-- +goose Down
drop table blob_usage;
drop table blob_keys;
drop table blob_tokens;
drop table blob_connections;
drop table blob_objects;
drop table blob_stores;
