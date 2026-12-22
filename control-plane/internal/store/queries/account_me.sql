-- name: SetDefaultOrg :exec
update users set default_org_id = $2 where id = $1;

-- name: GetDefaultOrgSlug :one
-- The default team, only while the person still belongs to it.
select o.slug from users u
join orgs o on o.id = u.default_org_id
join members m on m.org_id = o.id and m.user_id = u.id
where u.id = $1;

-- name: InsertPersonalToken :one
insert into personal_tokens (user_id, org_id, name, token_hash, token_hint, expires_at)
values ($1, $2, $3, $4, $5, $6) returning *;

-- name: ListPersonalTokens :many
select t.*, o.slug as org_slug from personal_tokens t left join orgs o on o.id = t.org_id
where t.user_id = $1 order by t.created_at desc, t.id;

-- name: DeletePersonalToken :execrows
delete from personal_tokens where id = $1 and user_id = $2;

-- name: GetPersonalTokenByHash :one
select t.id, t.user_id, t.org_id, t.expires_at, t.created_at, u.identity_sub, u.disabled_at
from personal_tokens t join users u on u.id = t.user_id
where t.token_hash = $1;

-- name: TouchPersonalToken :exec
-- Written at most once a minute per token.
update personal_tokens set last_used_at = now() where id = $1 and (last_used_at is null or last_used_at < now() - interval '1 minute');

-- name: InsertInvite :one
insert into invites (org_id, email, role, invited_by) values ($1, $2, $3, $4)
on conflict (org_id, lower(email)) where answered_at is null do update set role = excluded.role, invited_by = excluded.invited_by
returning *;

-- name: ListOpenInvitesForUser :many
-- Invitations to the person's e-mail address, to teams they are not in yet.
select i.id, i.role, i.created_at, o.slug as org_slug, o.name as org_name,
       coalesce(nullif(b.display_name, ''), b.username, '') as invited_by_name
from invites i
join orgs o on o.id = i.org_id
join users u on u.id = $1 and u.email is not null and lower(u.email) = lower(i.email)
left join users b on b.id = i.invited_by
where i.answered_at is null
  and not exists (select 1 from members m where m.org_id = i.org_id and m.user_id = $1)
order by i.created_at desc;

-- name: GetOpenInviteForUser :one
select i.* from invites i
join users u on u.id = $2 and u.email is not null and lower(u.email) = lower(i.email)
where i.id = $1 and i.answered_at is null
for update of i;

-- name: AnswerInvite :exec
update invites set answered_at = now(), accepted = $2 where id = $1;

-- name: GetNotificationPrefs :one
select prefs from notification_prefs where user_id = $1;

-- name: SetNotificationPrefs :exec
insert into notification_prefs (user_id, prefs) values ($1, $2)
on conflict (user_id) do update set prefs = excluded.prefs, updated_at = now();

-- name: LinkedGitHub :one
select github_user_id, github_login, github_linked_at, created_at, email from users where id = $1;

-- name: UnlinkGitHub :execrows
update users set github_user_id = null, github_login = null, github_linked_at = null where id = $1 and github_user_id is not null;

-- name: ListSoleOwnedOrgsWithOthers :many
-- Teams where this person is the only owner and somebody else is a member: they cannot leave those behind ownerless.
select o.slug from orgs o
join members m on m.org_id = o.id and m.user_id = $1 and m.role = 'owner'
where not exists (select 1 from members x where x.org_id = o.id and x.role = 'owner' and x.user_id <> $1)
  and exists (select 1 from members y where y.org_id = o.id and y.user_id <> $1);

-- name: DisableUser :exec
-- What deleting an account can do here (the login itself belongs to transform-identity): it can no longer sign in, and
-- its sessions, tokens, GitHub link and memberships of shared teams are gone.
update users set disabled_at = now(), github_user_id = null, github_login = null, github_linked_at = null, default_org_id = null
where id = $1;

-- name: LeaveSharedOrgs :exec
delete from members m where m.user_id = $1 and exists (select 1 from members y where y.org_id = m.org_id and y.user_id <> $1);

-- name: DeletePersonalTokensOfUser :exec
delete from personal_tokens where user_id = $1;
