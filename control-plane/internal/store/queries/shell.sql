-- name: InsertShellTicket :exec
insert into shell_tickets (org_id, service_env_id, user_id, credential, instance, token_hash, expires_at)
values ($1, $2, $3, $4, $5, $6, $7);

-- name: UseShellTicket :one
-- Spends a ticket: only the first caller with an unexpired one gets it.
update shell_tickets set used_at = now()
where token_hash = $1 and used_at is null and expires_at > now()
returning *;

-- name: DeleteOldShellTickets :exec
delete from shell_tickets where expires_at < now() - interval '1 hour';
