-- name: ListPlans :many
select * from plans order by rank;

-- name: GetPlan :one
select * from plans where id = $1;

-- name: GetOrgPlan :one
select p.* from plans p join orgs o on o.plan_id = p.id where o.id = $1;

-- name: SetOrgPlan :one
update orgs set plan_id = $2 where id = $1 returning *;
