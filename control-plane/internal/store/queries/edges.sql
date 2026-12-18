-- name: InsertEdge :one
insert into edges (name, token_hash, token_hint) values ($1, $2, $3) returning *;

-- name: GetEdgeByTokenHash :one
-- Revoked edges are not found: a revoked credential looks like one that never existed.
select * from edges where token_hash = $1 and revoked_at is null;

-- name: ListEdges :many
select * from edges order by created_at, name;

-- name: RevokeEdge :execrows
update edges set revoked_at = now() where name = $1 and revoked_at is null;

-- name: TouchEdge :exec
-- At most once every 20 seconds: a report arrives every few seconds and this is the only write on that path.
update edges set last_seen_at = now()
where id = $1 and (last_seen_at is null or last_seen_at < now() - interval '20 seconds');

-- name: CountLiveEdges :one
-- Edges that reported in the last 90 seconds.
select count(*) from edges where revoked_at is null and last_seen_at > now() - interval '90 seconds';
