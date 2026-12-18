-- name: UpsertArchiveBatch :exec
insert into archive_batches (scope, table_name, first_id, last_id, row_count, oldest_at, newest_at, object_key)
values ($1, $2, $3, $4, $5, $6, $7, $8)
on conflict (object_key) do update
set first_id = excluded.first_id, last_id = excluded.last_id, row_count = excluded.row_count,
    oldest_at = excluded.oldest_at, newest_at = excluded.newest_at;

-- name: ListArchiveBatches :many
-- The objects that hold a scope's rows of one table whose timestamps may fall in [from, to).
select * from archive_batches
where scope = $1 and table_name = $2 and newest_at >= $3 and oldest_at < $4
order by first_id, id;

-- name: ListOrgIDs :many
select id from orgs order by created_at;
