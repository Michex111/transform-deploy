-- name: ActiveDeploymentOfServiceEnv :one
-- The deployment being carried out for a service environment, if there is one.
select * from deployments where service_env_id = $1 and status in ('pending', 'in_progress') order by created_at desc limit 1;

-- name: LatestInstanceMetrics :many
-- The newest reading of each instance in the last few minutes.
select distinct on (instance) instance, cpu_avg, mem_avg, mem_limit, restarts, ts
from service_metrics
where service_env_id = $1 and res = 0 and ts > now() - interval '5 minutes'
order by instance, ts desc;
