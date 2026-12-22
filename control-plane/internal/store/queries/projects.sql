-- name: ListProjects :many
select * from projects
where org_id = $1 and archived_at is null
  and ($2::text = '' or full_name > $2::text)
order by full_name
limit $3;

-- name: GetProject :one
-- Every tenant lookup takes the organization id, so an id from another organization is simply not found.
select * from projects where org_id = $1 and id = $2;

-- name: ListServices :many
select * from services where org_id = $1 and project_id = $2 order by name;

-- name: ListEnvironments :many
select * from environments where org_id = $1 and project_id = $2 order by name;

-- name: UpdateProjectSettings :one
update projects set display_name = $3, commit_checks = $4 where org_id = $1 and id = $2 returning *;
