-- name: InsertWebhookOutbox :exec
insert into webhook_outbox (org_id, kind, project_id, service_env_id, payload) values ($1, $2, $3, $4, $5);

-- name: InsertMail :one
insert into mail_outbox (org_id, kind, to_addr, subject, body) values ($1, $2, $3, $4, $5) returning id;

-- name: ListUnsentMail :many
select * from mail_outbox where sent_at is null and attempts < $1 order by id limit $2;

-- name: MarkMailSent :exec
update mail_outbox set sent_at = now(), attempts = attempts + 1, last_error = null where id = $1;

-- name: MarkMailFailed :exec
update mail_outbox set attempts = attempts + 1, last_error = $2 where id = $1;
