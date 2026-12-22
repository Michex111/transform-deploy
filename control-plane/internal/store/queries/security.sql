-- name: SetOrgVerifiedCommits :one
update orgs set require_verified_commits = $2 where id = $1 returning *;

-- name: RevokeOrgTokens :one
update orgs set tokens_revoked_at = now() where id = $1 returning *;

-- name: GetOrgSecurity :one
select require_verified_commits, tokens_revoked_at from orgs where id = $1;

-- name: ListOrgTokens :many
-- The personal access tokens that can act in this team: those scoped to it, and members' unscoped ones.
select t.id, t.org_id, t.name, t.token_hint, t.created_at, t.last_used_at, t.expires_at,
       coalesce(nullif(u.display_name, ''), u.username, '')::text as owner
from personal_tokens t
join users u on u.id = t.user_id
join members m on m.user_id = t.user_id and m.org_id = $1
where t.org_id is null or t.org_id = $1
order by t.created_at desc;

-- name: DeleteOrgToken :execrows
-- Only a token scoped to the team is the team's to delete; an unscoped one is its owner's.
delete from personal_tokens where id = $1 and org_id = $2;

-- name: UserNames :many
select id, coalesce(nullif(display_name, ''), username, '')::text as name from users where id = any (@ids::uuid[]);

-- name: UsageHistory :many
-- What each project used per UTC day since a time: requests and bytes from the hourly rollups (and the raw points of
-- the current hour), build time, and instance-hours with memory from the hourly resource rollups.
with traffic as (
    select r.service_env_id, date_trunc('day', r.ts at time zone 'UTC') as day,
           (r.c2xx + r.c3xx + r.c4xx + r.c5xx) as requests, r.bytes_in, r.bytes_out
    from request_metrics r
    where r.org_id = @org_id and r.ts >= @since::timestamptz
      and (r.res = 3600 and r.ts < date_trunc('hour', now()) or r.res = 0 and r.ts >= date_trunc('hour', now()))
), used as (
    select service_env_id, day, sum(requests) as requests, sum(bytes_in) as bytes_in, sum(bytes_out) as bytes_out,
           0::double precision as build_seconds, 0::bigint as instance_hours, 0::double precision as mem_bytes_hours
    from traffic group by service_env_id, day
    union all
    select m.service_env_id, date_trunc('day', m.ts at time zone 'UTC'), 0, 0, 0, 0, count(*), sum(m.mem_avg)::double precision
    from service_metrics m
    where m.org_id = @org_id and m.res = 3600 and m.ts >= @since::timestamptz
    group by 1, 2
), per_env as (
    select se.project_id, u.day, u.requests, u.bytes_in, u.bytes_out, u.build_seconds, u.instance_hours, u.mem_bytes_hours
    from used u join service_envs se on se.id = u.service_env_id and se.org_id = @org_id
    union all
    select s.project_id, date_trunc('day', b.started_at at time zone 'UTC'), 0, 0, 0,
           extract(epoch from (b.finished_at - b.started_at)), 0, 0
    from builds b join services s on s.id = b.service_id
    where b.org_id = @org_id and b.started_at >= @since::timestamptz and b.finished_at is not null
)
select project_id, day::date as day,
       coalesce(sum(requests), 0)::bigint as requests, coalesce(sum(bytes_in), 0)::bigint as bytes_in,
       coalesce(sum(bytes_out), 0)::bigint as bytes_out, coalesce(sum(build_seconds), 0)::double precision as build_seconds,
       coalesce(sum(instance_hours), 0)::bigint as instance_hours, coalesce(sum(mem_bytes_hours), 0)::double precision as mem_bytes_hours
from per_env group by project_id, day order by day, project_id;

-- name: ListLogDrains :many
select * from log_drains where org_id = $1 order by created_at;

-- name: ListAllLogDrains :many
select * from log_drains order by created_at;

-- name: InsertLogDrain :one
-- Starts at what is already there: a drain sends what comes after it was made.
insert into log_drains (id, org_id, url, secret_enc, secret_hint, projects, cursor)
values ($1, $2, $3, $4, $5, $6, $7)
returning *;

-- name: DeleteLogDrain :execrows
delete from log_drains where id = $1 and org_id = $2;

-- name: DrainLines :many
select l.id, l.service_env_id, l.instance, l.stream, l.ts, l.line, s.name as service, e.name as environment, se.project_id
from runtime_logs l
join service_envs se on se.id = l.service_env_id
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
where l.service_env_id in (
        select x.id from service_envs x
        where x.org_id = @org_id and (cardinality(@projects::uuid[]) = 0 or x.project_id = any (@projects::uuid[])))
  and l.id > @after and l.ts < now() - interval '5 seconds'
order by l.id
limit @lim;

-- name: SetLogDrainSent :exec
update log_drains set cursor = $2, last_sent_at = now(), last_error = null where id = $1;

-- name: SetLogDrainError :exec
update log_drains set last_error = $2 where id = $1;
