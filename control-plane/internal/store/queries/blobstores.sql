-- name: ListBlobStores :many
select * from blob_stores where org_id = $1 order by created_at, id;

-- name: GetBlobStore :one
select * from blob_stores where org_id = $1 and id = $2;

-- name: GetBlobStoreByID :one
select * from blob_stores where id = $1;

-- name: CountBlobStores :one
select count(*) from blob_stores where org_id = $1;

-- name: LockBlobStores :exec
select pg_advisory_xact_lock(hashtextextended('blob:' || sqlc.arg('org_id')::uuid, 0));

-- name: InsertBlobStore :one
insert into blob_stores (org_id, name, region, access) values ($1, $2, $3, $4) returning *;

-- name: UpdateBlobStore :one
update blob_stores set name = coalesce(sqlc.narg('name'), name), access = coalesce(sqlc.narg('access'), access)
where org_id = sqlc.arg('org_id') and id = sqlc.arg('id') returning *;

-- name: SetBlobRotated :exec
update blob_stores set token_rotated_at = now() where id = $1;

-- name: DeleteBlobStore :execrows
delete from blob_stores where org_id = $1 and id = $2;

-- name: BlobStoreTotals :one
select coalesce(sum(size), 0)::bigint as size, count(*) filter (where pathname not like '%/')::bigint as objects
from blob_objects where store_id = $1;

-- name: BlobMonthUsage :one
select coalesce(sum(simple), 0)::bigint as simple, coalesce(sum(advanced), 0)::bigint as advanced,
       coalesce(sum(transfer_in + transfer_out), 0)::bigint as transfer
from blob_usage where store_id = $1 and hour >= date_trunc('month', now());

-- name: CountBlobUsage :exec
insert into blob_usage (store_id, org_id, hour, simple, advanced, transfer_in, transfer_out)
values ($1, $2, date_trunc('hour', now()), $3, $4, $5, $6)
on conflict (store_id, hour) do update set simple = blob_usage.simple + excluded.simple, advanced = blob_usage.advanced + excluded.advanced,
    transfer_in = blob_usage.transfer_in + excluded.transfer_in, transfer_out = blob_usage.transfer_out + excluded.transfer_out;

-- name: ListBlobUsage :many
select u.* from blob_usage u where u.org_id = $1 and u.hour >= $2 and u.hour < $3;

-- name: ListBlobObjects :many
-- What is under a prefix, in order (folders are worked out by the caller).
select * from blob_objects where store_id = $1 and starts_with(pathname, sqlc.arg('prefix')::text) order by pathname limit 10000;

-- name: GetBlobObject :one
select * from blob_objects where store_id = $1 and pathname = $2;

-- name: UpsertBlobObject :one
insert into blob_objects (store_id, pathname, size, content_type) values ($1, $2, $3, $4)
on conflict (store_id, pathname) do update set size = excluded.size, content_type = excluded.content_type, uploaded_at = now()
returning *;

-- name: DeleteBlobObjects :many
-- One object, or everything under a folder (a pathname ending in /).
delete from blob_objects where store_id = $1 and (pathname = sqlc.arg('pathname')::text
  or (right(sqlc.arg('pathname')::text, 1) = '/' and starts_with(pathname, sqlc.arg('pathname')::text)))
returning pathname;

-- name: ListBlobConnections :many
select c.*, p.full_name as project_name from blob_connections c join projects p on p.id = c.project_id
where c.store_id = $1 order by c.created_at;

-- name: ListOrgBlobConnections :many
select c.*, p.full_name as project_name from blob_connections c join projects p on p.id = c.project_id
where c.org_id = $1 order by c.created_at;

-- name: GetBlobConnection :one
select c.*, p.full_name as project_name from blob_connections c join projects p on p.id = c.project_id
where c.store_id = $1 and c.id = $2;

-- name: InsertBlobConnection :one
insert into blob_connections (store_id, org_id, project_id, prefix, environments, token, token_kind, s3)
values ($1, $2, $3, $4, $5, $6, $7, $8) returning *;

-- name: SetBlobConnectionPrefix :exec
update blob_connections set prefix = $2 where id = $1;

-- name: DeleteBlobConnection :exec
delete from blob_connections where id = $1;

-- name: ListBlobTokens :many
select * from blob_tokens where store_id = $1 order by created_at, id;

-- name: InsertBlobToken :one
insert into blob_tokens (store_id, org_id, name, kind, token_hash, hint, expires_at, connection_id)
values ($1, $2, $3, $4, $5, $6, $7, $8) returning *;

-- name: GetBlobTokenByHash :one
select t.*, s.org_id as store_org from blob_tokens t join blob_stores s on s.id = t.store_id where t.token_hash = $1;

-- name: TouchBlobToken :exec
update blob_tokens set last_used_at = now() where id = $1 and (last_used_at is null or last_used_at < now() - interval '1 minute');

-- name: RevokeBlobToken :execrows
update blob_tokens set revoked_at = now() where store_id = $1 and id = $2 and revoked_at is null;

-- name: GetBlobToken :one
select * from blob_tokens where store_id = $1 and id = $2;

-- name: RevokeConnectionTokens :exec
update blob_tokens set revoked_at = now() where connection_id = $1 and revoked_at is null;

-- name: RevokeConnectionKeys :exec
update blob_keys set revoked_at = now() where connection_id = $1 and revoked_at is null;

-- name: ExpireConnectionTokens :exec
-- Rotation: the connection's tokens stop working at $2 (now, or after the overlap).
update blob_tokens set expires_at = least(coalesce(expires_at, sqlc.arg('until')::timestamptz), sqlc.arg('until')::timestamptz)
where connection_id = sqlc.arg('connection_id') and revoked_at is null;

-- name: ListBlobKeys :many
select * from blob_keys where store_id = $1 order by created_at, id;

-- name: CountActiveBlobKeys :one
select count(*) from blob_keys where store_id = $1 and revoked_at is null;

-- name: InsertBlobKey :one
insert into blob_keys (store_id, org_id, name, access_key_id, secret_enc, hint, connection_id)
values ($1, $2, $3, $4, $5, $6, $7) returning *;

-- name: GetBlobKeyByAccessKey :one
select * from blob_keys where access_key_id = $1;

-- name: GetBlobKey :one
select * from blob_keys where store_id = $1 and id = $2;

-- name: RevokeBlobKey :execrows
update blob_keys set revoked_at = now() where store_id = $1 and id = $2 and revoked_at is null;

-- name: TouchBlobKey :exec
update blob_keys set last_used_at = now() where id = $1 and (last_used_at is null or last_used_at < now() - interval '1 minute');

-- name: ProjectServiceEnvs :many
-- The live service environments of a project, with their environment's name (what a connection writes to).
select se.id, se.org_id, s.name as service_name, e.name as environment_name
from service_envs se join services s on s.id = se.service_id join environments e on e.id = se.environment_id
where se.project_id = $1 and se.deleted_at is null order by s.name, e.name;

-- name: ProjectEnvironmentNames :many
select name from environments where project_id = $1 order by name;
