-- +goose Up
-- The plan catalogue the dashboard, its docs and its pricing page are built on: Hobby (id hobby), Pro (id team)
-- and Scale (id scale), with the instance sizes nano, small, medium and large. Organizations keep their place:
-- free becomes hobby, starter becomes team and pro becomes scale. Every limit the platform areas need
-- (firewall, CDN, observability, storage, sandboxes, sleep, protection) is plan data, so one checker answers them all.
insert into plans (id, name, rank, limits) values
    ('hobby', 'Hobby', 110, '{
        "max_services": 3, "max_instances": 3, "instance_types": ["nano"], "shell": false,
        "disk_max_gb": 1, "log_retention_days": 3, "metrics_retention_days": 3,
        "concurrent_builds": 1, "builds_per_day": 20, "max_domains": 3,
        "edge_requests_per_sec": 20, "event_retention_days": 7,
        "firewall": {"rules": 3, "rate_limits": 1, "ip_blocks": 10, "bypasses": 0},
        "routing_rules": 10, "redirects": 0, "notebooks": 0, "alerts": 0,
        "blob_stores": 1, "sandboxes": 1, "sandbox_max_min": 60,
        "pro_ranges": false, "observability_plus": false, "analytics": false, "speed_insights": false,
        "always_on": false, "sleep_after_max_min": 15, "deployment_protection": false,
        "blob": {"storage_bytes": 1000000000, "simple_ops": 10000, "advanced_ops": 2000, "transfer_bytes": 10000000000}}'),
    ('team', 'Pro', 120, '{
        "max_services": 25, "max_instances": 25, "instance_types": ["nano", "small", "medium"], "shell": true,
        "disk_max_gb": 20, "log_retention_days": 14, "metrics_retention_days": 30,
        "concurrent_builds": 3, "builds_per_day": 200, "max_domains": 25,
        "edge_requests_per_sec": 200, "event_retention_days": 30,
        "firewall": {"rules": 40, "rate_limits": 5, "ip_blocks": 100, "bypasses": 10},
        "routing_rules": 100, "redirects": 1000, "notebooks": 20, "alerts": 10,
        "blob_stores": 5, "sandboxes": 10, "sandbox_max_min": 300,
        "pro_ranges": true, "observability_plus": true, "analytics": true, "speed_insights": true,
        "always_on": true, "sleep_after_max_min": 60, "deployment_protection": true,
        "blob": {"storage_bytes": 100000000000, "simple_ops": 1000000, "advanced_ops": 100000, "transfer_bytes": 1000000000000}}'),
    ('scale', 'Scale', 130, '{
        "max_services": 200, "max_instances": 200, "instance_types": ["nano", "small", "medium", "large"], "shell": true,
        "disk_max_gb": 200, "log_retention_days": 30, "metrics_retention_days": 90,
        "concurrent_builds": 10, "builds_per_day": 2000, "max_domains": 200,
        "edge_requests_per_sec": 2000, "event_retention_days": 90,
        "firewall": {"rules": 100, "rate_limits": 20, "ip_blocks": 500, "bypasses": 50},
        "routing_rules": 1000, "redirects": 10000, "notebooks": 100, "alerts": 50,
        "blob_stores": 25, "sandboxes": 50, "sandbox_max_min": 300,
        "pro_ranges": true, "observability_plus": true, "analytics": true, "speed_insights": true,
        "always_on": true, "sleep_after_max_min": 60, "deployment_protection": true,
        "blob": {"storage_bytes": 1000000000000, "simple_ops": 10000000, "advanced_ops": 1000000, "transfer_bytes": 10000000000000}}');

update orgs set plan_id = case plan_id when 'free' then 'hobby' when 'starter' then 'team' when 'pro' then 'scale' else plan_id end;
alter table orgs alter column plan_id set default 'hobby';
delete from plans where id in ('free', 'starter', 'pro');
update plans set rank = rank - 100 where id in ('hobby', 'team', 'scale');

-- Instance sizes chosen in the dashboard (overrides); a transform.yaml that still names an old size is read through
-- the catalogue's aliases (internal/compute).
update service_env_settings
   set overrides = jsonb_set(overrides, '{run.instance_type}', to_jsonb(case overrides ->> 'run.instance_type'
         when 'free' then 'nano' when 'starter' then 'small' when 'standard' then 'medium' when 'pro' then 'large' end))
 where overrides ->> 'run.instance_type' in ('free', 'starter', 'standard', 'pro');

-- +goose Down
update service_env_settings
   set overrides = jsonb_set(overrides, '{run.instance_type}', to_jsonb(case overrides ->> 'run.instance_type'
         when 'nano' then 'free' when 'small' then 'starter' when 'medium' then 'standard' when 'large' then 'pro' end))
 where overrides ->> 'run.instance_type' in ('nano', 'small', 'medium', 'large');
insert into plans (id, name, rank, limits) values
    ('free', 'Free', 110, '{
        "max_services": 3, "max_instances": 1, "instance_types": ["free"], "shell": false,
        "disk_max_gb": 0, "log_retention_days": 1, "metrics_retention_days": 1, "concurrent_builds": 2,
        "builds_per_day": 50, "max_domains": 10, "edge_requests_per_sec": 50, "event_retention_days": 30}'),
    ('starter', 'Starter', 120, '{
        "max_services": 10, "max_instances": 2, "instance_types": ["free", "starter"], "shell": true,
        "disk_max_gb": 10, "log_retention_days": 7, "metrics_retention_days": 7, "concurrent_builds": 3,
        "builds_per_day": 300, "max_domains": 50, "edge_requests_per_sec": 500, "event_retention_days": 90}'),
    ('pro', 'Pro', 130, '{
        "max_services": -1, "max_instances": 10, "instance_types": ["free", "starter", "standard", "pro"], "shell": true,
        "disk_max_gb": 100, "log_retention_days": 30, "metrics_retention_days": 30, "concurrent_builds": 5,
        "builds_per_day": 2000, "max_domains": 200, "edge_requests_per_sec": 5000, "event_retention_days": 365}');
update orgs set plan_id = case plan_id when 'hobby' then 'free' when 'team' then 'starter' when 'scale' then 'pro' else plan_id end;
alter table orgs alter column plan_id set default 'free';
delete from plans where id in ('hobby', 'team', 'scale');
update plans set rank = rank - 100 where id in ('free', 'starter', 'pro');
