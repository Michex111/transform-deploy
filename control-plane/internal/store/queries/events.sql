-- name: InsertServiceEvent :one
-- The project is taken from the service environment when one is given, so callers cannot
-- disagree with the database about which project it belongs to.
insert into service_events (org_id, project_id, service_env_id, kind, actor_kind, actor_id, payload)
select $1,
       coalesce(se.project_id, sqlc.narg('project_id')::uuid),
       se.id, $2, $3, sqlc.narg('actor_id')::uuid, $4
from (select 1) as one
left join service_envs se on se.org_id = $1 and se.id = sqlc.narg('service_env_id')::uuid
returning *;

-- name: ListServiceEvents :many
-- Newest first. After and Before are exclusive cursors on the id; 0 means unbounded.
select * from service_events
where org_id = $1
  and (sqlc.narg('project_id')::uuid is null or project_id = sqlc.narg('project_id')::uuid)
  and (sqlc.narg('service_env_id')::uuid is null or service_env_id = sqlc.narg('service_env_id')::uuid)
  and (cardinality(sqlc.arg('kinds')::text[]) = 0 or kind = any (sqlc.arg('kinds')::text[]))
  and (sqlc.narg('actor_id')::uuid is null or actor_id = sqlc.narg('actor_id')::uuid)
  and (sqlc.narg('from_time')::timestamptz is null or created_at >= sqlc.narg('from_time')::timestamptz)
  and (sqlc.narg('to_time')::timestamptz is null or created_at < sqlc.narg('to_time')::timestamptz)
  and (sqlc.arg('before')::bigint = 0 or id < sqlc.arg('before')::bigint)
order by id desc
limit sqlc.arg('lim');

-- name: ListServiceEventsAfter :many
-- Oldest first, for following a stream: everything newer than the cursor.
select * from service_events
where org_id = $1
  and id > sqlc.arg('after')::bigint
  and (sqlc.narg('project_id')::uuid is null or project_id = sqlc.narg('project_id')::uuid)
  and (sqlc.narg('service_env_id')::uuid is null or service_env_id = sqlc.narg('service_env_id')::uuid)
  and (cardinality(sqlc.arg('kinds')::text[]) = 0 or kind = any (sqlc.arg('kinds')::text[]))
order by id
limit sqlc.arg('lim');

-- name: LatestServiceEventID :one
select coalesce(max(id), 0)::bigint from service_events where org_id = $1;
