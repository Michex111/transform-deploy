-- name: GetBillingAccount :one
select * from billing_accounts where org_id = $1;

-- name: EnsureBillingAccount :one
-- A team's billing row, made with its creator's address the first time it is needed.
insert into billing_accounts (org_id, billing_email)
select o.id, coalesce(u.email, '') from orgs o left join users u on u.id = o.created_by where o.id = $1
on conflict (org_id) do update set org_id = excluded.org_id
returning *;

-- name: SetBillingEmail :exec
update billing_accounts set billing_email = $2, updated_at = now() where org_id = $1;

-- name: SetSubscription :exec
update billing_accounts set interval = $2, renews_at = $3, provider = $4, updated_at = now() where org_id = $1;

-- name: SetCard :exec
update billing_accounts set card_brand = $2, card_last4 = $3, card_exp_month = $4, card_exp_year = $5, updated_at = now() where org_id = $1;

-- name: ClearSubscription :exec
update billing_accounts set interval = 'month', renews_at = null, updated_at = now() where org_id = $1;

-- name: SetSpend :exec
update billing_accounts set spend_limit_cents = $2, spend_alerts = $3, pause_at_limit = $4, updated_at = now() where org_id = $1;

-- name: SetPaused :exec
update billing_accounts set paused_at = $2, updated_at = now() where org_id = $1;

-- name: StartSpendPeriod :exec
update billing_accounts set period_start = $2, spend_alerted = '{}', paused_at = null, updated_at = now() where org_id = $1;

-- name: MarkSpendAlerted :exec
update billing_accounts set spend_alerted = array(select distinct unnest(spend_alerted || $2::integer[]) order by 1) where org_id = $1;

-- name: ListBillingAccountsWithLimits :many
select b.*, o.slug, o.name as org_name from billing_accounts b join orgs o on o.id = b.org_id
where b.spend_limit_cents is not null or b.paused_at is not null;

-- name: InsertInvoice :one
insert into invoices (org_id, number, amount_cents, status, plan_id, plan_name, interval, period_start, period_end, billed_to)
values ($1, 'TRF-' || to_char(now(), 'YYYY') || '-' || lpad(nextval('invoice_number_seq')::text, 4, '0'), $2, $3, $4, $5, $6, $7, $8, $9)
returning *;

-- name: ListInvoices :many
select * from invoices where org_id = $1 order by issued_at desc, number desc;

-- name: GetInvoice :one
select * from invoices where org_id = $1 and id = $2;

-- name: MarkUsageAlerted :execrows
insert into usage_alerts (org_id, what, day) values ($1, $2, current_date) on conflict do nothing;

-- name: ListOrgAdminsEmails :many
select u.id, u.email from members m join users u on u.id = m.user_id
where m.org_id = $1 and m.role in ('owner', 'admin') and u.email is not null and u.disabled_at is null;

-- name: SumOrgUsageSince :one
-- What the organization used since a time, for spend: requests and bytes the edge served (from the hourly rollups where
-- an hour has one, else from the raw points, so each hour is counted once) and build minutes.
with h as (
  select service_env_id, ts, (c2xx + c3xx + c4xx + c5xx) as n, bytes_out from request_metrics
  where org_id = $1 and res = 3600 and ts >= date_trunc('hour', sqlc.arg(since)::timestamptz)
), raw as (
  select r.c2xx + r.c3xx + r.c4xx + r.c5xx as n, r.bytes_out from request_metrics r
  where r.org_id = $1 and r.res = 0 and r.ts >= sqlc.arg(since)::timestamptz
    and not exists (select 1 from h where h.service_env_id = r.service_env_id and h.ts = date_trunc('hour', r.ts))
)
select
  ((select coalesce(sum(n), 0) from h) + (select coalesce(sum(n), 0) from raw))::bigint as requests,
  ((select coalesce(sum(bytes_out), 0) from h) + (select coalesce(sum(bytes_out), 0) from raw))::bigint as bytes_out,
  (select coalesce(sum(extract(epoch from (coalesce(b.finished_at, now()) - b.started_at)) / 60), 0)
     from builds b where b.org_id = $1 and b.started_at >= sqlc.arg(since)::timestamptz)::float8 as build_minutes;
