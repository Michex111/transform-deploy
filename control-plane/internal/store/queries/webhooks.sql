-- name: CountWebhooks :one
select count(*) from webhooks where org_id = $1;

-- name: InsertWebhook :one
insert into webhooks (id, org_id, url, events, secret_enc, secret_hint, created_by)
values ($1, $2, $3, $4, $5, $6, $7) returning *;

-- name: ListWebhooks :many
select * from webhooks where org_id = $1 order by created_at, id;

-- name: GetWebhook :one
select * from webhooks where org_id = $1 and id = $2;

-- name: GetWebhookByID :one
select * from webhooks where id = $1;

-- name: UpdateWebhook :one
update webhooks set enabled = coalesce(sqlc.narg('enabled'), enabled), events = coalesce(sqlc.narg('events'), events)
where org_id = sqlc.arg('org_id') and id = sqlc.arg('id') returning *;

-- name: DeleteWebhook :execrows
delete from webhooks where org_id = $1 and id = $2;

-- name: ListLastWebhookDeliveries :many
-- The last attempted delivery of each of an organization's webhooks.
select distinct on (webhook_id) * from webhook_deliveries
where org_id = $1 and at is not null
order by webhook_id, at desc, id;

-- name: ListWebhookDeliveries :many
select * from webhook_deliveries where webhook_id = $1 and at is not null order by at desc, id limit $2;

-- name: ClaimWebhookOutbox :many
-- Events not yet turned into deliveries, oldest first. Locked until the caller's transaction ends.
select * from webhook_outbox where dispatched_at is null order by id limit $1 for update skip locked;

-- name: MarkWebhookOutboxDispatched :exec
update webhook_outbox set dispatched_at = now() where id = any(sqlc.arg('ids')::bigint[]);

-- name: ListSubscribedWebhooks :many
-- The enabled webhooks that listen to kind and existed when the event happened.
select * from webhooks
where org_id = sqlc.arg('org_id') and enabled and sqlc.arg('kind')::text = any(events) and created_at <= sqlc.arg('at');

-- name: InsertWebhookDelivery :one
insert into webhook_deliveries (id, webhook_id, org_id, outbox_id, event, body, next_attempt_at)
values ($1, $2, $3, $4, $5, $6, $7) returning *;

-- name: ClaimDueWebhookDeliveries :many
-- Deliveries whose time has come. Each is leased (moved forward by the lease) so a crash in the middle of a send only
-- delays it; recording the attempt replaces the lease.
update webhook_deliveries set next_attempt_at = now() + sqlc.arg('lease')::interval
where id in (
    select d.id from webhook_deliveries d where d.next_attempt_at <= now()
    order by d.next_attempt_at limit sqlc.arg('max') for update skip locked
) returning *;

-- name: RecordWebhookAttempt :exec
update webhook_deliveries
set attempts = attempts + 1, at = sqlc.arg('at'), status = sqlc.narg('status'), ms = sqlc.arg('ms'), ok = sqlc.arg('ok'),
    last_error = sqlc.narg('last_error'), next_attempt_at = sqlc.narg('next_attempt_at')
where id = sqlc.arg('id');

-- name: FinishWebhookDelivery :exec
-- Ends a delivery without an attempt (its webhook was turned off).
update webhook_deliveries set next_attempt_at = null, last_error = $2 where id = $1;

-- name: PruneWebhookDeliveries :execrows
delete from webhook_deliveries where created_at < $1 and next_attempt_at is null;

-- name: PruneWebhookOutbox :execrows
delete from webhook_outbox where dispatched_at is not null and dispatched_at < $1;

-- name: ListOrgMemberEmails :many
select u.id, u.email from members m join users u on u.id = m.user_id
where m.org_id = $1 and u.email is not null and u.disabled_at is null;

-- name: LockOrgWebhooks :exec
-- Serializes creating webhooks in one organization, so the count limit holds.
select pg_advisory_xact_lock(hashtextextended('webhooks:' || sqlc.arg('org_id')::uuid, 0));
