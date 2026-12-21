-- name: GetWebStats :one
select * from web_stats where service_env_id = $1;

-- name: SetAnalyticsEnabled :one
insert into web_stats (service_env_id, org_id, analytics_enabled, analytics_since) values ($1, $2, $3, case when $3 then now() end)
on conflict (service_env_id) do update set analytics_enabled = excluded.analytics_enabled,
    analytics_since = case when excluded.analytics_enabled and not web_stats.analytics_enabled then now() else web_stats.analytics_since end
returning *;

-- name: SetInsightsEnabled :one
insert into web_stats (service_env_id, org_id, insights_enabled, insights_since) values ($1, $2, $3, case when $3 then now() end)
on conflict (service_env_id) do update set insights_enabled = excluded.insights_enabled,
    insights_since = case when excluded.insights_enabled and not web_stats.insights_enabled then now() else web_stats.insights_since end
returning *;

-- name: ListInsightsEnabled :many
-- The service environments whose routers serve the Speed Insights script and take its beacon.
select service_env_id from web_stats where insights_enabled;

-- name: ListVitals :many
select * from web_vitals where service_env_id = $1 and ts >= $2 and ts < $3 and device = $4
  and (sqlc.arg('nav')::text = 'all' or nav = sqlc.arg('nav')::text)
order by ts desc limit 50000;

-- name: PruneVitals :execrows
delete from web_vitals v using orgs o join plans p on p.id = o.plan_id
where v.org_id = o.id and v.ts < now() - make_interval(days => coalesce((p.limits->>'metrics_retention_days')::int, 7));
