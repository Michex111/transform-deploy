-- name: ListOrgServiceEnvLabels :many
-- The organization's live service environments with the names a request-log summary shows ("api · production").
select se.id, se.project_id, s.name as service_name, e.name as environment_name
from service_envs se
join services s on s.id = se.service_id
join environments e on e.id = se.environment_id
where se.org_id = $1 and se.deleted_at is null
order by s.name, e.name;
