-- name: RecentSpans :many
-- The newest spans of a window (the list filters them further).
select * from spans where service_env_id = $1 and start_ms >= $2 and start_ms <= $3 order by start_ms desc limit $4;

-- name: TraceRoots :many
-- The root spans of some traces (no parent, or a parent that is not in the trace).
select distinct on (s.trace_id) s.* from spans s
where s.service_env_id = $1 and s.trace_id = any(sqlc.arg('trace_ids')::text[])
order by s.trace_id, (s.parent_id is null or not exists (select 1 from spans p where p.service_env_id = s.service_env_id and p.trace_id = s.trace_id and p.span_id = s.parent_id)) desc, s.start_ms;

-- name: TraceSpans :many
select * from spans where service_env_id = $1 and trace_id = $2 order by start_ms, (parent_id is not null), span_id limit 5000;

-- name: PruneSpans :execrows
-- Spans older than their organization's metrics retention (7 days when the plan names none).
delete from spans s using orgs o join plans p on p.id = o.plan_id
where s.org_id = o.id
  and s.start_ms < (extract(epoch from now() - make_interval(days => coalesce((p.limits->>'metrics_retention_days')::int, 7))) * 1000)::bigint;
