-- name: ListSleepCandidates :many
-- Awake, running container services, with what decides whether they sleep: their settings, their plan, and when they
-- were last busy (a request, their deployment, or their last wake).
select se.id, se.org_id, se.base_spec, s.name as service_name, coalesce(st.overrides, '{}')::jsonb as overrides, o.plan_id,
       greatest(
         coalesce((select max(m.ts) from request_metrics m where m.service_env_id = se.id and m.res = 0
                     and (m.c2xx + m.c3xx + m.c4xx + m.c5xx) > 0), 'epoch'::timestamptz),
         coalesce(d.finished_at, d.created_at),
         coalesce((select max(w.woke_at) from service_wakes w where w.service_env_id = se.id), 'epoch'::timestamptz)
       )::timestamptz as busy_at
from service_envs se
join services s on s.id = se.service_id
join orgs o on o.id = se.org_id
join deployments d on d.id = se.current_deployment_id
left join service_env_settings st on st.service_env_id = se.id
where s.type = 'container' and se.deleted_at is null and se.suspended_at is null and o.suspended_at is null
  and se.slept_at is null and se.current_deployment_id is not null and se.base_spec is not null;

-- name: MarkAsleep :one
update service_envs set slept_at = now() where id = $1 and slept_at is null and suspended_at is null and deleted_at is null returning *;

-- name: MarkAwake :one
update service_envs set slept_at = null where id = $1 and slept_at is not null returning *;

-- name: InsertWake :exec
insert into service_wakes (service_env_id, org_id, ms, trigger) values ($1, $2, $3, $4);

-- name: WakeStats :one
-- Wakes in the last 24 hours and their median time.
select count(*)::int as wakes,
       coalesce(percentile_disc(0.5) within group (order by ms), -1)::int as p50
from service_wakes where service_env_id = $1 and woke_at > now() - interval '24 hours';

-- name: GetServiceEnvByID :one
select * from service_envs where id = $1;
