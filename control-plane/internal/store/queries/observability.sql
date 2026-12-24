-- name: ListNotebooks :many
select * from notebooks where org_id = $1 order by created_at desc, id;

-- name: CountNotebooks :one
select count(*) from notebooks where org_id = $1;

-- name: GetNotebook :one
select * from notebooks where org_id = $1 and id = $2;

-- name: InsertNotebook :one
insert into notebooks (org_id, name, created_by, cells) values ($1, $2, $3, $4) returning *;

-- name: UpdateNotebook :one
update notebooks set name = coalesce(sqlc.narg('name'), name), cells = coalesce(sqlc.narg('cells'), cells), updated_at = now()
where org_id = sqlc.arg('org_id') and id = sqlc.arg('id') returning *;

-- name: DeleteNotebook :execrows
delete from notebooks where org_id = $1 and id = $2;

-- name: LockOrgObservability :exec
select pg_advisory_xact_lock(hashtextextended('observability:' || sqlc.arg('org_id')::uuid, 0));

-- name: ListAlerts :many
select * from alerts where org_id = $1 order by created_at desc, id;

-- name: CountAlerts :one
select count(*) from alerts where org_id = $1;

-- name: GetAlert :one
select * from alerts where org_id = $1 and id = $2;

-- name: InsertAlert :one
insert into alerts (org_id, name, query, window_min, op, threshold) values ($1, $2, $3, $4, $5, $6) returning *;

-- name: SetAlertEnabled :one
update alerts set enabled = $3 where org_id = $1 and id = $2 returning *;

-- name: DeleteAlert :execrows
delete from alerts where org_id = $1 and id = $2;

-- name: ListAlertsToCheck :many
-- Every alert, oldest check first (disabled ones only to show them as disabled).
select * from alerts order by last_checked_at nulls first, id limit 5000;

-- name: LockAlert :one
select * from alerts where id = $1 for update;

-- name: RecordAlertCheck :one
update alerts set state = $2, value = $3, last_fired_at = coalesce(sqlc.narg('fired_at'), last_fired_at), last_checked_at = now()
where id = $1 returning *;
