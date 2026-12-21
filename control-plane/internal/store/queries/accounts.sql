-- name: UpsertUserBySub :one
insert into users (identity_sub, username, email, display_name, last_login_at)
values ($1, $2, $3, $4, now())
on conflict (identity_sub) do update
    set username = case when excluded.username <> '' then excluded.username else users.username end,
        email = coalesce(excluded.email, users.email),
        display_name = case when excluded.display_name <> '' then excluded.display_name else users.display_name end,
        last_login_at = now()
returning *;

-- name: EnsureUserBySub :one
-- Creates a bare account for a subject that has not signed in yet; never touches an existing one.
insert into users (identity_sub) values ($1)
on conflict (identity_sub) do update set identity_sub = excluded.identity_sub
returning *;

-- name: GrantPlatformAdmin :exec
insert into platform_admins (user_id) values ($1) on conflict do nothing;

-- name: GetUser :one
select * from users where id = $1;

-- name: GetUserBySub :one
select * from users where identity_sub = $1;

-- name: IsPlatformAdmin :one
select exists (select 1 from platform_admins where user_id = $1);

-- name: CreateOrg :one
insert into orgs (slug, name, created_by) values ($1, $2, $3) returning *;

-- name: GetOrg :one
select * from orgs where id = $1;

-- name: GetOrgBySlug :one
-- An organization being deleted is gone.
select * from orgs where slug = $1 and deleting_at is null;

-- name: ListOrgsForUser :many
select o.id, o.slug, o.name, o.created_at, o.suspended_at, o.suspended_reason, m.role
from orgs o
join members m on m.org_id = o.id
where m.user_id = $1 and o.deleting_at is null
order by o.slug;

-- name: GetMemberRole :one
select role from members where org_id = $1 and user_id = $2;

-- name: AddMember :one
insert into members (org_id, user_id, role) values ($1, $2, $3)
on conflict (org_id, user_id) do nothing
returning *;

-- name: SetMemberRole :execrows
update members set role = $3 where org_id = $1 and user_id = $2;

-- name: RemoveMember :execrows
delete from members where org_id = $1 and user_id = $2;

-- name: CountOwners :one
select count(*) from members where org_id = $1 and role = 'owner';

-- name: ListMembers :many
select u.id as user_id, u.username, u.email, u.display_name, m.role, m.created_at
from members m
join users u on u.id = m.user_id
where m.org_id = $1
order by u.username, u.id;

-- name: LockOrgMembers :many
-- Serialises role changes in one organization so the last owner cannot be removed concurrently.
select user_id from members where org_id = $1 and role = 'owner' for update;

-- name: CreateSession :one
insert into sessions (token_hash, user_id, expires_at, idle_expires_at, user_agent)
values ($1, $2, $3, $4, $5)
returning *;

-- name: GetSessionByHash :one
select s.id, s.user_id, s.expires_at, s.idle_expires_at, s.last_seen_at
from sessions s
join users u on u.id = s.user_id
where s.token_hash = $1
  and s.expires_at > now()
  and s.idle_expires_at > now()
  and u.disabled_at is null;

-- name: TouchSession :exec
update sessions set last_seen_at = now(), idle_expires_at = $2 where id = $1;

-- name: DeleteSessionByHash :exec
delete from sessions where token_hash = $1;

-- name: DeleteSessionsForUser :exec
delete from sessions where user_id = $1;

-- name: DeleteExpiredSessions :execrows
delete from sessions where expires_at <= now() or idle_expires_at <= now();

-- name: InsertAudit :exec
insert into audit_log (org_id, actor_user_id, actor_kind, action, target_kind, target_id, metadata)
values ($1, $2, $3, $4, $5, $6, $7);

-- name: ListAudit :many
select * from audit_log
where org_id = $1 and ($2::bigint = 0 or id < $2::bigint)
order by id desc
limit $3;

-- name: GetUserByEmail :one
select * from users
where lower(email) = lower($1) and disabled_at is null
order by created_at
limit 1;

-- name: DeleteSessionByID :exec
delete from sessions where id = $1 and user_id = $2;

-- name: CountOrgsOwnedBy :one
select count(*) from members where user_id = $1 and role = 'owner';

-- name: GetMemberDetail :one
select u.id as user_id, u.username, u.email, u.display_name, m.role, m.created_at
from members m
join users u on u.id = m.user_id
where m.org_id = $1 and m.user_id = $2;

-- name: SuspendOrg :one
-- Only a running organization can be suspended again with a new reason or by a new person: the first
-- suspension's time is kept.
update orgs
set suspended_at = coalesce(suspended_at, now()), suspended_reason = $2, suspended_by = $3
where id = $1
returning *;

-- name: ResumeOrg :one
update orgs set suspended_at = null, suspended_reason = null, suspended_by = null where id = $1 returning *;

-- name: OrgSuspension :one
select suspended_at, suspended_reason from orgs where id = $1;

-- name: CancelOrgBuilds :many
-- A suspended organization's queued builds end at once and its running ones are told to stop.
update builds
set cancel_requested_at = coalesce(cancel_requested_at, now()),
    status = case when status = 'queued' then 'canceled' else status end,
    finished_at = case when status = 'queued' then now() else finished_at end,
    error = case when status = 'queued' then 'the organization was suspended' else error end
where org_id = $1 and status in ('queued', 'running')
returning id, status;
