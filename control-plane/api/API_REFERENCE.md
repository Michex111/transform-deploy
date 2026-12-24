# Transform control plane: API reference

> Generated from [`openapi.yaml`](openapi.yaml) by `npm run docs:api` in `web/`. Do not edit by hand; change the spec and regenerate.

`openapi.yaml` is the source of truth for every request the dashboard makes. The control plane serves every operation here, each with the role it declares (`control-plane/tests/unit/api/contract_test.go`, and the RBAC matrix in `control-plane/tests/integration/api`). `web/tests/contract/openapi.test.ts` fails if the dashboard's mock backend (`web/src/api/mock/`) and the spec drift apart.

## Conventions

- **Base path** `/api/v1`. **Auth** `Authorization: Bearer <token>`, `X-API-Key`, or the `cp_session` cookie (unsafe methods by cookie also send `X-CSRF-Token` from `GET /api/v1/me`).
- **Errors** are RFC 9457 `application/problem+json` (`type, title, status, detail, code, request_id`). An organization you are not in is **404**, never 403.
- **Roles** low to high: `viewer`, `developer`, `admin`, `owner`. Each operation lists the lowest that may call it. Too low is **403**.
- **Plan gates** are listed as *plan limit*. A feature the plan lacks is **402** with `code: plan_required`, `feature` and `required_plan`; a count at its limit is **409** (see the operation).
- **Time** in query strings and series is Unix **seconds** (`from`, `to`, `t`); `*_at` fields are RFC 3339 strings. Span `start` is milliseconds.
- **Lists** answer `{ "items": [...] }`, with `next_cursor` where paged.
- **Request bodies** are JSON. Unknown fields are ignored; a missing or invalid one is **400** with `errors[{field, message}]`.

## Contents

- [account](#account) (21)
- [orgs](#orgs) (19)
- [members](#members) (4)
- [github](#github) (3)
- [projects](#projects) (12)
- [deployments](#deployments) (30)
- [builds](#builds) (4)
- [domains](#domains) (5)
- [events](#events) (1)
- [platform](#platform) (2)
- [observability](#observability) (11)
- [traces](#traces) (3)
- [firewall](#firewall) (10)
- [cdn](#cdn) (14)
- [analytics](#analytics) (3)
- [insights](#insights) (3)
- [storage](#storage) (21)
- [sandboxes](#sandboxes) (13)
- [drives](#drives) (1)
- [daemons](#daemons) (1)
- [hosts](#hosts) (5)
- [billing](#billing) (9)
- [webhooks](#webhooks) (6)
- [protection](#protection) (5)
- [Control-plane work by area](#control-plane-work-by-area)
- [Schemas](#schemas)

## account

**Used by:** Sign in, the account menu.

### `POST /api/v1/auth/login`

**Sign in with an email or username and password; starts a dashboard session** · operationId `authLogin` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `login` | string | yes |  |
| `password` | string | yes |  |

**Answer** `204` Signed in: the session cookie is set

```bash
curl -X POST 'https://transform.example/api/v1/auth/login' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"login":"string","password":"string"}'
```

### `POST /api/v1/auth/register`

**Create an account** · operationId `authRegister` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `username` | string | yes |  |
| `email` | string | yes |  |
| `password` | string | yes |  |
| `first_name` | string |  |  |
| `last_name` | string |  |  |

**Answer** `201`

| Field | Type | Required | Notes |
|---|---|---|---|
| `email_verified` | boolean | yes |  |

```bash
curl -X POST 'https://transform.example/api/v1/auth/register' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"username":"string","email":"string","password":"string"}'
```

### `POST /api/v1/auth/verify-email`

**Confirm an email address with the token from the email** · operationId `authVerifyEmail` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `token` | string | yes |  |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `username` | string | yes |  |
| `already_verified` | boolean | yes |  |

```bash
curl -X POST 'https://transform.example/api/v1/auth/verify-email' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"token":"string"}'
```

### `POST /api/v1/auth/resend-verification`

**Send the confirmation email again** · operationId `authResendVerification` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `email` | string | yes |  |

**Answer** `202` Done

```bash
curl -X POST 'https://transform.example/api/v1/auth/resend-verification' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"email":"string"}'
```

### `POST /api/v1/auth/forgot-password`

**Send a password reset email** · operationId `authForgotPassword` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `email` | string | yes |  |

**Answer** `202` Done

```bash
curl -X POST 'https://transform.example/api/v1/auth/forgot-password' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"email":"string"}'
```

### `POST /api/v1/auth/reset-password`

**Set a new password with the token from the email** · operationId `authResetPassword` · role `public`

Needs no credentials. Only requests from the dashboard's own origin are accepted, and they are rate limited.

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `token` | string | yes |  |
| `password` | string | yes |  |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `username` | string | yes |  |

```bash
curl -X POST 'https://transform.example/api/v1/auth/reset-password' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"token":"string","password":"string"}'
```

### `GET /api/v1/me`

**The signed-in user, their organizations and the CSRF token** · operationId `getMe` · role `user`

**Answer** `200`

Schema: [Me](#schema-me)

```bash
curl -X GET 'https://transform.example/api/v1/me' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/me`

**Choose your default team (any signed-in user)** · operationId `updateMe` · role `user`

Name, username and avatar belong to transform-identity; change them there.

**Body**

Schema: [MeInput](#schema-meinput)

**Answer** `200`

Schema: [Me](#schema-me)

```bash
curl -X PATCH 'https://transform.example/api/v1/me' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"default_org":"string"}'
```

### `DELETE /api/v1/me`

**Delete your account (any signed-in user)** · operationId `deleteMe` · role `user`

`confirm` is your username. 409 while you are the only owner of a team that has other members: hand it over or delete it first.

**Body**

Schema: [ConfirmInput](#schema-confirminput)

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/me' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"confirm":"string"}'
```

### `DELETE /api/v1/session`

**Sign out (ends the cookie session)** · operationId `deleteSession` · role `user`

**Answer** `204` signed out

```bash
curl -X DELETE 'https://transform.example/api/v1/session' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/me/tokens`

**Your personal access tokens (any signed-in user)** · operationId `listPersonalTokens` · role `user`

Never includes a token's value, only the last four characters.

**Answer** `200`

Schema: [PersonalTokenList](#schema-personaltokenlist)

```bash
curl -X GET 'https://transform.example/api/v1/me/tokens' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/me/tokens`

**Create a personal access token (any signed-in user)** · operationId `createPersonalToken` · role `user`

Returns the token once, in this response. Send it as `Authorization: Bearer <token>` or give it to `transform login --token`. `scope` is `full` (every team you belong to) or one team's slug.

**Body**

Schema: [PersonalTokenInput](#schema-personaltokeninput)

**Answer** `201`

Schema: [PersonalTokenCreated](#schema-personaltokencreated)

```bash
curl -X POST 'https://transform.example/api/v1/me/tokens' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string"}'
```

### `DELETE /api/v1/me/tokens/{token_id}`

**Revoke a personal access token (any signed-in user)** · operationId `deletePersonalToken` · role `user`

It stops working at once and leaves the list.

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/me/tokens/<token_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/me/invites`

**Invitations to join teams (any signed-in user)** · operationId `listMyInvites` · role `user`

**Answer** `200`

Schema: [InviteList](#schema-invitelist)

```bash
curl -X GET 'https://transform.example/api/v1/me/invites' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/invites/{invite_id}/accept`

**Accept an invitation (any signed-in user)** · operationId `acceptInvite` · role `user`

You become a member with the role in the invitation. Answers the updated `Me`.

**Answer** `200`

Schema: [Me](#schema-me)

```bash
curl -X POST 'https://transform.example/api/v1/invites/<invite_id>/accept' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/invites/{invite_id}/decline`

**Decline an invitation (any signed-in user)** · operationId `declineInvite` · role `user`

**Answer** `204` done

```bash
curl -X POST 'https://transform.example/api/v1/invites/<invite_id>/decline' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/me/identities`

**Sign-in methods linked to your account (any signed-in user)** · operationId `listIdentities` · role `user`

**Answer** `200`

Schema: [IdentityList](#schema-identitylist)

```bash
curl -X GET 'https://transform.example/api/v1/me/identities' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/me/identities/{provider}`

**Link a sign-in method (any signed-in user)** · operationId `linkIdentity` · role `user`

Answers `url` to send the browser to when the provider needs a consent screen; the identity appears after it returns. `url` is null when it was linked at once.

**Answer** `200`

Schema: [IdentityLink](#schema-identitylink)

```bash
curl -X POST 'https://transform.example/api/v1/me/identities/<provider>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/me/identities/{provider}`

**Unlink a sign-in method (any signed-in user)** · operationId `unlinkIdentity` · role `user`

409 when it is the last one: you would not be able to sign in.

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/me/identities/<provider>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/me/notification-prefs`

**Which events notify you, and where (any signed-in user)** · operationId `getNotificationPrefs` · role `user`

**Answer** `200`

Schema: [NotificationPrefs](#schema-notificationprefs)

```bash
curl -X GET 'https://transform.example/api/v1/me/notification-prefs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/me/notification-prefs`

**Replace your notification preferences (any signed-in user)** · operationId `setNotificationPrefs` · role `user`

**Body**

Schema: [NotificationPrefs](#schema-notificationprefs)

**Answer** `200`

Schema: [NotificationPrefs](#schema-notificationprefs)

```bash
curl -X PUT 'https://transform.example/api/v1/me/notification-prefs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"prefs":{"deploy_failed":{"in_app":false,"email":false},"alert_fired":{"in_app":false,"email":false},"usage_80":{"in_app":false,"email":false},"invite":{"in_app":false,"email":false}}}'
```

## orgs

**Used by:** Projects, Usage, Members, Activity, Audit log, Settings.

### `GET /api/v1/orgs`

**Organizations you belong to** · operationId `listOrgs` · role `user`

**Answer** `200`

Schema: [OrgMembershipList](#schema-orgmembershiplist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs`

**Create an organization; you become its owner** · operationId `createOrg` · role `user`

The slug may not be one the dashboard uses for its own top-level pages: `login`, `signup`, `design`, `home`, `pricing`, `changelog`, `help`, `docs`, `account`, `api`, `auth`, `assets`, `healthz`, `status`, `forgot-password`, `reset-password`, `verify-email`, `new-team`. Those are 422.

**Body**

Schema: [CreateOrgRequest](#schema-createorgrequest)

**Answer** `201`

Schema: [OrgMembership](#schema-orgmembership)

```bash
curl -X POST 'https://transform.example/api/v1/orgs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"slug":"string","name":"string"}'
```

### `GET /api/v1/orgs/{org}`

**One organization (viewer)** · operationId `getOrg` · role `viewer`

**Answer** `200`

Schema: [OrgMembership](#schema-orgmembership)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/suspend`

**Suspend an organization (platform admin; audited). Its sites answer 503, nothing in it can be changed or started, its containers keep running.** · operationId `suspendOrg` · role `platform_admin`

**Body**

Schema: [SuspendOrgRequest](#schema-suspendorgrequest)

**Answer** `200`

Schema: [Org](#schema-org)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/suspend' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"reason":"string"}'
```

### `POST /api/v1/orgs/{org}/resume`

**Lift an organization's suspension (platform admin; audited)** · operationId `resumeOrg` · role `platform_admin`

**Answer** `200`

Schema: [Org](#schema-org)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/resume' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/audit`

**Audit log, newest first (admin)** · operationId `listAudit` · role `admin`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `limit` | integer |  |  |
| `cursor` | string |  | Opaque value from a previous response's next_cursor |

**Answer** `200`

Schema: [AuditList](#schema-auditlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/audit' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/usage/history`

**What each project used per day (viewer)** · operationId `getUsageHistory` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `days` | integer |  |  |

**Answer** `200`

Schema: [UsageHistory](#schema-usagehistory)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/usage/history' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/security`

**The team's security rules and the access tokens that reach it (admin)** · operationId `getSecurity` · role `admin`

**Answer** `200`

Schema: [Security](#schema-security)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/security' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/security`

**Change the security rules (owner)** · operationId `updateSecurity` · role `owner`

**Body**

Schema: [UpdateSecurityRequest](#schema-updatesecurityrequest)

**Answer** `200`

Schema: [Security](#schema-security)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/security' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"require_verified_commits":false}'
```

### `POST /api/v1/orgs/{org}/security/revoke-tokens`

**Refuse every access token made before now (owner)** · operationId `revokeTeamTokens` · role `owner`

**Answer** `200`

Schema: [Security](#schema-security)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/security/revoke-tokens' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/security/tokens/{token_id}`

**Delete a token that is scoped to this team (admin)** · operationId `deleteTeamToken` · role `admin`

**Answer** `204` deleted

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/security/tokens/<token_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/log-drains`

**Where runtime logs are sent (admin)** · operationId `listLogDrains` · role `admin`

**Answer** `200`

Schema: [LogDrainList](#schema-logdrainlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/log-drains' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/log-drains`

**Send runtime logs to an HTTPS address (admin)** · operationId `createLogDrain` · role `admin`

**Body**

Schema: [CreateLogDrainRequest](#schema-createlogdrainrequest)

**Answer** `201`

Schema: [CreatedLogDrain](#schema-createdlogdrain)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/log-drains' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"url":"string"}'
```

### `DELETE /api/v1/orgs/{org}/log-drains/{drain_id}`

**Stop sending to an address (admin)** · operationId `deleteLogDrain` · role `admin`

**Answer** `204` removed

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/log-drains/<drain_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/plan`

**The organization's plan with its limits, feature flags and the instance types it may use (viewer)** · operationId `getOrgPlan` · role `viewer`

**Answer** `200`

Schema: [PlanState](#schema-planstate)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/plan' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/plan`

**Move an organization to another plan (platform admin; audited)** · operationId `setOrgPlan` · role `platform_admin`

**Body**

Schema: [SetPlanRequest](#schema-setplanrequest)

**Answer** `200`

Schema: [PlanState](#schema-planstate)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/plan' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"plan":"string"}'
```

### `GET /api/v1/plans`

**Every plan, smallest first, so a client can show what an upgrade would add (any signed-in user)** · operationId `listPlans` · role `user`

**Answer** `200`

Schema: [PlanList](#schema-planlist)

```bash
curl -X GET 'https://transform.example/api/v1/plans' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/usage`

**What the organization uses now, to compare with its plan's limits (viewer)** · operationId `getOrgUsage` · role `viewer`

Read by the Usage page's meters. Counts match what the plan limits cap.

**Answer** `200`

Schema: [OrgUsage](#schema-orgusage)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/usage' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/delete`

**Delete the organization and everything in it (owner)** · operationId `deleteOrg` · role `owner`

`confirm` is the slug. It cannot be undone.

**Body**

Schema: [ConfirmInput](#schema-confirminput)

**Answer** `204` done

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/delete' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"confirm":"string"}'
```

## members

**Used by:** Members.

### `GET /api/v1/orgs/{org}/members`

**Members (viewer). Email addresses are shown to admins and owners only.** · operationId `listMembers` · role `viewer`

**Answer** `200`

Schema: [MemberList](#schema-memberlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/members' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/members`

**Add a person who has already signed in once (admin). Only owners can add owners.** · operationId `addMember` · role `admin`

**Body**

Schema: [AddMemberRequest](#schema-addmemberrequest)

**Answer** `201`

Schema: [Member](#schema-member)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/members' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"email":"string","role":"viewer"}'
```

### `PATCH /api/v1/orgs/{org}/members/{user_id}`

**Change a member's role (admin). Only owners can change or grant ownership; the last owner cannot be demoted.** · operationId `updateMember` · role `admin`

**Body**

Schema: [UpdateMemberRequest](#schema-updatememberrequest)

**Answer** `200`

Schema: [Member](#schema-member)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/members/<user_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"role":"viewer"}'
```

### `DELETE /api/v1/orgs/{org}/members/{user_id}`

**Remove a member (admin), or leave yourself. The last owner cannot be removed.** · operationId `removeMember` · role `admin`

**Answer** `204` removed

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/members/<user_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## github

**Used by:** Import a repository.

### `GET /api/v1/orgs/{org}/github/installations`

**GitHub App installations connected to the organization (admin)** · operationId `listGitHubInstallations` · role `admin`

`connect_path` is where a browser goes to install the GitHub App for this organization (it needs a signed-in session).

**Answer** `200`

Schema: [GitHubInstallationList](#schema-githubinstallationlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/github/installations' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/github/installations/{installation_id}/repos`

**Repositories an installation can access, and whether each is already a project (admin)** · operationId `listGitHubRepos` · role `admin`

**Answer** `200`

Schema: [GitHubRepoList](#schema-githubrepolist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/github/installations/<installation_id>/repos' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/github/installations/{installation_id}/repos/{repo_id}/config`

**The services a repository's transform.yaml declares, before importing it (admin)** · operationId `inspectGitHubRepo` · role `admin`

Reads the file at the head of the default branch. A missing file or one with errors is a 200 that says so, so the person can fix it or import anyway.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `path` | string |  |  |

**Answer** `200`

Schema: [GitHubRepoConfig](#schema-githubrepoconfig)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/github/installations/<installation_id>/repos/<repo_id>/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## projects

**Used by:** Project pages, Settings → Environments and Hooks, Create New.

### `GET /api/v1/orgs/{org}/projects`

**Projects (viewer)** · operationId `listProjects` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `limit` | integer |  |  |
| `cursor` | string |  | Opaque value from a previous response's next_cursor |

**Answer** `200`

Schema: [ProjectList](#schema-projectlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects`

**Import a repository as a project (admin)** · operationId `importProject` · role `admin`

Creates the project with a `production` environment on the repository's default branch, and resolves the branch's current head so the first deploy needs no push.

**Body**

Schema: [ImportProjectRequest](#schema-importprojectrequest)

**Answer** `201`

Schema: [ImportedProject](#schema-importedproject)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"installation_id":"string","repo_id":0}'
```

### `GET /api/v1/orgs/{org}/projects/{project_id}`

**A project with its environments and services (viewer)** · operationId `getProject` · role `viewer`

**Answer** `200`

Schema: [ProjectDetail](#schema-projectdetail)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/projects/{project_id}`

**A project's name and whether commits get a check (admin)** · operationId `updateProject` · role `admin`

**Body**

Schema: [UpdateProjectRequest](#schema-updateprojectrequest)

**Answer** `200`

Schema: [Project](#schema-project)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/projects/<project_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"display_name":"string","commit_checks":false}'
```

### `DELETE /api/v1/orgs/{org}/projects/{project_id}`

**Archive a project (admin). Pushes stop being processed; running services are left alone.** · operationId `archiveProject` · role `admin`

**Answer** `204` archived

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/projects/<project_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/environments`

**Add an environment that deploys a branch (admin)** · operationId `createEnvironment` · role `admin`

**Body**

Schema: [CreateEnvironmentRequest](#schema-createenvironmentrequest)

**Answer** `201`

Schema: [Environment](#schema-environment)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/environments' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","branch":"string"}'
```

### `GET /api/v1/orgs/{org}/projects/{project_id}/pushes`

**The push timeline, newest first, with what was decided for every service (viewer)** · operationId `listPushes` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `limit` | integer |  |  |
| `cursor` | string |  | Opaque value from a previous response's next_cursor |

**Answer** `200`

Schema: [PushList](#schema-pushlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/pushes' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/projects/{project_id}/environments/{environment_id}`

**Rename an environment, point it at another branch, hold its pushes back (auto_deploy false) or change where its services may run (admin). Send only what changes.** · operationId `updateEnvironment` · role `admin`

**Body**

Schema: [UpdateEnvironmentRequest](#schema-updateenvironmentrequest)

**Answer** `200`

Schema: [Environment](#schema-environment)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/environments/<environment_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","branch":"string","auto_deploy":false,"host_selector":{}}'
```

### `DELETE /api/v1/orgs/{org}/projects/{project_id}/environments/{environment_id}`

**Delete an environment that has nothing running (admin); delete or suspend its services first** · operationId `deleteEnvironment` · role `admin`

**Answer** `204` deleted

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/environments/<environment_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/protection/bypass`

**Make a new bypass secret for automation, replacing any old one (admin)** · operationId `createProtectionBypass` · role `admin`

**Answer** `201`

Schema: [ProtectionBypass](#schema-protectionbypass)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/protection/bypass' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/projects/{project_id}/protection/bypass`

**Revoke the bypass secret (admin)** · operationId `deleteProtectionBypass` · role `admin`

**Answer** `204` revoked

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/protection/bypass' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/delete`

**Delete a project and everything in it (admin)** · operationId `deleteProject` · role `admin`

Unlike archiving, this removes its services, deployments, builds, environment variables, domains and logs. `confirm` is the repository name after the slash. It cannot be undone.

**Body**

Schema: [ConfirmInput](#schema-confirminput)

**Answer** `204` done

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/delete' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"confirm":"string"}'
```

## deployments

Deployments, environment variables and secrets.

**Used by:** Deployments, Environment Variables, Logs, Settings.

### `GET /api/v1/orgs/{org}/projects/{project_id}/deploy-hooks`

**The project's deploy hooks, without their addresses (developer)** · operationId `listDeployHooks` · role `developer`

**Answer** `200`

Schema: [DeployHookList](#schema-deployhooklist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/deploy-hooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/deploy-hooks`

**Make a hook that deploys an environment when its address is called (admin). The address is returned once.** · operationId `createDeployHook` · role `admin`

**Body**

Schema: [CreateDeployHookRequest](#schema-createdeployhookrequest)

**Answer** `201`

Schema: [CreatedDeployHook](#schema-createddeployhook)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/deploy-hooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","environment":"string"}'
```

### `DELETE /api/v1/orgs/{org}/projects/{project_id}/deploy-hooks/{hook_id}`

**Stop a hook from working; its address answers 404 from now on (admin)** · operationId `revokeDeployHook` · role `admin`

**Answer** `204` revoked

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/deploy-hooks/<hook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/projects/{project_id}/service-envs`

**Every service in every environment of the project, and what each runs (viewer)** · operationId `listServiceEnvs` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `include_deleted` | boolean |  | Also list the ones that were deleted (to find one to restore) |

**Answer** `200`

Schema: [ServiceEnvList](#schema-serviceenvlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/service-envs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/deploy`

**Resolve the head of an environment's branch as if it had just been pushed (developer). With force, services are redeployed even if nothing changed.** · operationId `deployProject` · role `developer`

**Body**

Schema: [DeployProjectRequest](#schema-deployprojectrequest)

**Answer** `202`

Schema: [DeployProjectResponse](#schema-deployprojectresponse)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/deploy' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"environment":"string"}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}`

**One service in one environment (viewer)** · operationId `getServiceEnv` · role `viewer`

**Answer** `200`

Schema: [ServiceEnv](#schema-serviceenv)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/service-envs/{service_env_id}`

**Stop a service in this environment and take it out of use; pushes no longer deploy it. History is kept and it can be restored (admin)** · operationId `deleteServiceEnv` · role `admin`

**Answer** `200`

Schema: [ServiceEnv](#schema-serviceenv)

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/suspend`

**Stop the service; its addresses answer 503 and deployments wait until it is resumed (developer)** · operationId `suspendServiceEnv` · role `developer`

**Answer** `200`

Schema: [ServiceEnv](#schema-serviceenv)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/suspend' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/wake`

**Wake a sleeping service now instead of on its next request (developer)** · operationId `wakeServiceEnv` · role `developer`

Starts the service and answers when it is ready to take requests. 409 when it is not asleep, and when it is suspended or deleted (resume or restore it instead).

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `woke_in_ms` | integer | yes | How long the wake took, in milliseconds |

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/wake' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/resume`

**Start a suspended service again with the release that was running (developer)** · operationId `resumeServiceEnv` · role `developer`

**Answer** `200`

Schema: [ServiceEnv](#schema-serviceenv)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/resume' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/restore`

**Bring a deleted service back with the release that was running (admin)** · operationId `restoreServiceEnv` · role `admin`

**Answer** `200`

Schema: [ServiceEnv](#schema-serviceenv)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/restore' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/deployments`

**Deployments of a service environment, newest first (viewer)** · operationId `listDeployments` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `limit` | integer |  |  |

**Answer** `200`

Schema: [DeploymentList](#schema-deploymentlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/deployments' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/deployments`

**Deploy a build that already exists (developer). Without build_id it redeploys what is running; with one it rolls to that build.** · operationId `createDeployment` · role `developer`

**Body**

Schema: [CreateDeploymentRequest](#schema-createdeploymentrequest)

**Answer** `202`

Schema: [Deployment](#schema-deployment)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/deployments' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"build_id":"string"}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/logs`

**What the service's container wrote (viewer). Secret values are masked by the host agent. One JSON object per line; with follow the response stays open until the client leaves or the logs end.** · operationId `getServiceEnvLogs` · role `viewer`

Hosts that ship their logs (capability `log_ship`) have them stored: history outlives the container, can be searched (`q`, a case-insensitive substring) and is kept as long as the plan's `log_retention_days`. Lines arrive within a few seconds of being written. Other hosts are read live from the container, where only `tail`, `follow` and `since` apply. Each stored line has `id`, `ts`, `stream` (stdout, stderr or system), `instance` and `data` (the line and its newline). A stored response without `follow` ends with a line `{"done":true,"ok":true,"next":"CURSOR"}` when more lines match: send `cursor=CURSOR` for the next page. `search` is `substring`.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `tail` | integer |  | Only the last N matching lines (at most 5000). Without it, 100 when nothing narrows the request and every matching line (in pages) when something does. 0 is every matching line. |
| `follow` | boolean |  |  |
| `since` | integer (int64) |  | Only output at or after this Unix time (seconds) |
| `until` | integer (int64) |  | Stored logs only. Only output before this Unix time (seconds) |
| `source` | `stored` \| `live` |  | `stored` or `live`. Default: stored when the host ships logs or when a stored-only parameter is given, otherwise live. |
| `q` | string |  | Stored logs only. Only lines containing this text, ignoring case (at most 200 characters) |
| `stream` | `stdout` \| `stderr` |  | Stored logs only |
| `instance` | integer |  | Stored logs only |
| `deployment_id` | string (uuid) |  | Stored logs only. Only lines written while this deployment was the newest of the service |
| `cursor` | string |  | Stored logs only. Continue after the `next` of the previous page |
| `limit` | integer |  | Stored logs only. Lines per page (default 1000, at most 5000) |

**Answer** `200` ok

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/logs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/metrics`

**What the service uses and serves over time (viewer)** · operationId `getServiceEnvMetrics` · role `viewer`

Named series over a time range. Resource series (`cpu`, `memory`, `memory_limit`, `network_rx`, `network_tx`, `restarts`) come from the host's agent every few seconds and are summed over the instances unless `instance` picks one. Request series (`requests`, `status_*`, `latency_*`) come from the router. The range is read from the finest data that still exists for its start (what was measured for a day, a point a minute for a week, a point an hour beyond), no further back than the plan's `metrics_retention_days`. A point is `[unix seconds, value]`, with `null` where nothing was measured. The step is raised to what the data has and to at most 1000 points a series; the answer says what it used.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `series` | [MetricSeriesName](#schema-metricseriesname)[] |  | Which series, comma separated. Default all. |
| `from` | integer (int64) |  | Start, Unix seconds. Default an hour before `to`. |
| `to` | integer (int64) |  | End, Unix seconds, exclusive. Default now. |
| `step` | integer |  | Seconds per point. Default a two-hundredth of the range. |
| `instance` | integer |  |  |

**Answer** `200`

Schema: [MetricsResult](#schema-metricsresult)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/metrics' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/instances`

**How many copies of the service run, their size, and where each one is (viewer)** · operationId `getServiceEnvInstances` · role `viewer`

The live release's instances, with the host each runs on and its state as the host last reported it, and the deployment that is changing them, if one is. To change the number or the size, set `run.instances` or `run.instance_type` in the service's settings.

**Answer** `200`

Schema: [InstancesState](#schema-instancesstate)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/instances' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/connect`

**How to reach a service and how to work with it (viewer)** · operationId `getServiceEnvConnect` · role `viewer`

The address the service answers on, its custom domains with the DNS records still to create, the port and protocol it listens on, the deploy hooks that start a deploy of its environment (developers see them; their addresses are shown only when a hook is created), and commands to copy. Addresses between services are not offered: the hosts do not share a private network yet.

**Answer** `200`

Schema: [ConnectInfo](#schema-connectinfo)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/connect' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/disk`

**The persistent disk of a service (viewer)** · operationId `getServiceEnvDisk` · role `viewer`

Whether the service has a disk, how big it is, how much it holds, which host it lives on, and when its data is deleted if it was detached. A disk is attached, resized and detached through the settings (`run.disk.mount_path` and `run.disk.size`) or `transform.yaml`.

**Answer** `200`

Schema: [DiskState](#schema-diskstate)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/disk' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/service-envs/{service_env_id}/disk`

**Delete the data of a detached disk now (admin)** · operationId `deleteServiceEnvDisk` · role `admin`

Without waiting for the retention period. Refused while the service is configured to have a disk: detach it first. The data is deleted from its host as soon as nothing is using it; it cannot be brought back.

**Answer** `200`

Schema: [DiskState](#schema-diskstate)

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/disk' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/shell-tickets`

**Ask to open a shell in a running instance (developer; the plan must include shells)** · operationId `createShellTicket` · role `developer`

Returns a ticket that is good for one connection in the next 30 seconds, from the same credential that asked for it. Connect with `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/shell?ticket=...` as a WebSocket (subprotocol `transform.shell.v1`). The first message the client sends is text JSON `{"type":"start","command":[...],"tty":true,"cols":80,"rows":24}` (an empty command opens the container's own shell). After that: binary frames are standard input; text JSON `{"type":"resize","cols":..,"rows":..}` and `{"type":"eof"}`. The server sends binary frames whose first byte says the stream (1 standard output, 2 standard error) and the rest is the output, and text JSON `{"type":"started"}`, then `{"type":"exit","code":N}` or `{"type":"error","code":"...","message":"..."}` as the last message. What is typed and printed is not stored or logged; opening and closing are recorded with who, which instance and for how long.

**Body**

Schema: [CreateShellTicketRequest](#schema-createshellticketrequest)

**Answer** `201`

Schema: [ShellTicket](#schema-shellticket)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/shell-tickets' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"instance":0}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/env`

**Environment variables. Secret values are never returned (viewer).** · operationId `getEnv` · role `viewer`

**Answer** `200`

Schema: [EnvState](#schema-envstate)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/env' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/service-envs/{service_env_id}/env`

**Set and remove up to 200 variables in one step: one new version, and one redeploy of a running service with the new values (developer)** · operationId `updateEnv` · role `developer`

**Body**

Schema: [UpdateEnvRequest](#schema-updateenvrequest)

**Answer** `200`

Schema: [EnvState](#schema-envstate)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/env' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"set":[{"key":"string","value":"string"}],"unset":["string"]}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/settings`

**The settings of a service environment, each with where its value comes from (viewer)** · operationId `getServiceSettings` · role `viewer`

**Answer** `200`

Schema: [ServiceSettings](#schema-servicesettings)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/settings' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/service-envs/{service_env_id}/settings`

**Override or restore settings for one service environment (developer). transform.yaml stays the base. A service that has been deployed is re-resolved at the head of its branch so the change takes effect; the response names that push.** · operationId `updateServiceSettings` · role `developer`

**Body**

Schema: [UpdateSettingsRequest](#schema-updatesettingsrequest)

**Answer** `200`

Schema: [UpdateSettingsResponse](#schema-updatesettingsresponse)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/settings' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"set":{},"unset":["string"]}'
```

### `GET /api/v1/orgs/{org}/deployments/{deployment_id}`

**A deployment with where it ran and what happened (viewer)** · operationId `getDeployment` · role `viewer`

**Answer** `200`

Schema: [DeploymentDetail](#schema-deploymentdetail)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/deployments/<deployment_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/deployments/{deployment_id}/cancel`

**Cancel a deployment that has not finished (developer)** · operationId `cancelDeployment` · role `developer`

**Answer** `200`

Schema: [Deployment](#schema-deployment)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/deployments/<deployment_id>/cancel' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/shared-env`

**Variables the team shares with chosen projects (viewer)** · operationId `listSharedEnv` · role `viewer`

**Answer** `200`

Schema: [SharedEnvList](#schema-sharedenvlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/shared-env' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/shared-env/{key}`

**Add or change a shared variable and the projects that get it (admin)** · operationId `setSharedEnv` · role `admin`

**Body**

Schema: [SetSharedEnvRequest](#schema-setsharedenvrequest)

**Answer** `200`

Schema: [SharedEnvVar](#schema-sharedenvvar)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/shared-env/<key>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"secret":false,"projects":["string"]}'
```

### `DELETE /api/v1/orgs/{org}/shared-env/{key}`

**Remove a shared variable (admin)** · operationId `deleteSharedEnv` · role `admin`

**Answer** `204` removed

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/shared-env/<key>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/projects/{project_id}/env-warnings`

**Secrets that have the same value in production as in another environment (developer)** · operationId `listEnvWarnings` · role `developer`

**Answer** `200`

Schema: [EnvWarningList](#schema-envwarninglist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/env-warnings' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## builds

**Used by:** Deployment detail (build log).

### `GET /api/v1/orgs/{org}/services/{service_id}/builds`

**A service's builds, newest first (viewer)** · operationId `listServiceBuilds` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `limit` | integer |  |  |

**Answer** `200`

Schema: [BuildList](#schema-buildlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/services/<service_id>/builds' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/builds/{build_id}`

**One build (viewer)** · operationId `getBuild` · role `viewer`

**Answer** `200`

Schema: [Build](#schema-build)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/builds/<build_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/builds/{build_id}/cancel`

**Stop a queued or running build (developer)** · operationId `cancelBuild` · role `developer`

**Answer** `200`

Schema: [Build](#schema-build)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/builds/<build_id>/cancel' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/builds/{build_id}/logs`

**The build log (viewer). With `Accept - text/event-stream` it follows the build live, as server-sent events; otherwise it returns what exists as one JSON object per line.** · operationId `getBuildLogs` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `after` | integer (int64) |  | Only lines after this sequence number (an SSE client's Last-Event-ID does the same) |
| `follow` | boolean |  | With NDJSON, keep the response open until the build ends |

**Answer** `200` ok

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/builds/<build_id>/logs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## domains

Hostnames services are served on.

**Used by:** Domains.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/domains`

**The hostnames a service environment is served on (viewer)** · operationId `listDomains` · role `viewer`

**Answer** `200`

Schema: [DomainList](#schema-domainlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/domains' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/domains`

**Claim a hostname of your own (admin). It serves nothing until its DNS TXT record is verified.** · operationId `createDomain` · role `admin`

**Body**

Schema: [CreateDomainRequest](#schema-createdomainrequest)

**Answer** `201`

Schema: [Domain](#schema-domain)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/domains' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"hostname":"string"}'
```

### `PATCH /api/v1/orgs/{org}/domains/{domain_id}`

**Make a hostname redirect to another one of the same service, or serve again (admin)** · operationId `updateDomain` · role `admin`

**Body**

Schema: [UpdateDomainRequest](#schema-updatedomainrequest)

**Answer** `200`

Schema: [Domain](#schema-domain)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/domains/<domain_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"redirect_to":"string"}'
```

### `DELETE /api/v1/orgs/{org}/domains/{domain_id}`

**Stop serving a hostname of your own (admin). The platform's name for the service cannot be removed.** · operationId `deleteDomain` · role `admin`

**Answer** `204` removed

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/domains/<domain_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/domains/{domain_id}/verify`

**Check the DNS TXT record and start serving the hostname if it is right (admin)** · operationId `verifyDomain` · role `admin`

**Answer** `200`

Schema: [Domain](#schema-domain)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/domains/<domain_id>/verify' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## events

The organization timeline, live and past.

**Used by:** Activity, the notification bell.

### `GET /api/v1/orgs/{org}/events`

**What happened to the organization's services, newest first (viewer). With `Accept - text/event-stream` it follows the timeline live instead: events come as server-sent events whose id is the event id, and a client that reconnects with `Last-Event-ID` (or `after`) continues without gaps or repeats.** · operationId `listEvents` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `project` | string (uuid) |  | Only events of this project |
| `service_env` | string (uuid) |  | Only events of this service environment |
| `kind` | [EventKind](#schema-eventkind)[] |  | Only these kinds (repeat the parameter for several) |
| `actor` | string (uuid) |  | Only what this person did |
| `from` | string (date-time) |  |  |
| `to` | string (date-time) |  |  |
| `limit` | integer |  |  |
| `cursor` | string |  | Opaque value from a previous response's next_cursor |
| `after` | integer (int64) |  | Streaming only. Start after this event id; without it, and without Last-Event-ID, only new events are sent. |

**Answer** `200`

Schema: [EventList](#schema-eventlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/events' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## platform

Plan limits and edge summaries shared by several pages.

**Used by:** Every page with a time range or a plan gate.

### `GET /api/v1/orgs/{org}/platform-limits`

**What the plan includes of the platform areas (viewer)** · operationId `getPlatformLimits` · role `viewer`

Counts of firewall rules, redirects, routing rules, notebooks, alerts, blob stores and running sandboxes, plus which time ranges and products the plan opens. These could become keys of `plan.limits`.

**Answer** `200`

Schema: [PlatformLimitsResponse](#schema-platformlimitsresponse)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/platform-limits' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/edge/summary`

**What the edge routers saw for one service environment (viewer)** · operationId `getEdgeSummary` · role `viewer`

Per-request records aggregated per minute and by dimension. Feeds Observability, Firewall traffic, CDN and Analytics. A bad group or `to <= from` is 400.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `group` | `route` \| `path` \| `host` \| `method` \| `status` \| `ip` \| `country` \| `as_name` \| `ua` \| `bot` \| `referrer` \| `router` \| `cache` |  | Dimension to group by |
| `limit` | integer |  |  |

**Answer** `200`

Schema: [EdgeSummary](#schema-edgesummary)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/edge/summary' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## observability

Metric queries over the edge request log, notebooks and alerts.

**Used by:** Observability: Overview, Query, Notebooks, Alerts, Services, Edge Requests.

### `GET /api/v1/orgs/{org}/observability/summary`

**The edge summary across the services in scope (viewer)** · operationId `getObservabilitySummary` · role `viewer`

With group=service each group has `ref` (the service environment id) and `project_id`, so a row can open that service.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `group` | `service` \| `route` \| `path` \| `host` \| `method` \| `status` \| `ip` \| `country` \| `as_name` \| `ua` \| `bot` \| `referrer` \| `router` \| `cache` |  |  |
| `limit` | integer |  |  |
| `service_env` | string |  | One service environment |
| `env` | string |  | Every environment with this name |

**Answer** `200`

Schema: [EdgeSummary](#schema-edgesummary)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/observability/summary' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/observability/query`

**Run a metric query (viewer)** · operationId `runObservabilityQuery` · role `viewer` · plan limit `observability_plus`

At most 50 rows, largest first. Ranges past 12 hours and custom queries need `observability_plus`; else 402 `plan_required`. A metric or aggregation that does not fit is 400.

**Body**

Schema: [QueryRequest](#schema-queryrequest)

**Answer** `200`

Schema: [QueryResult](#schema-queryresult)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/observability/query' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"metric":"string","agg":"string","by":["string"],"filter":[[{}]],"from":0,"to":0}'
```

### `GET /api/v1/orgs/{org}/observability/notebooks`

**Saved queries (viewer)** · operationId `listNotebooks` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Notebook](#schema-notebook)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/observability/notebooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/observability/notebooks`

**Create a notebook (developer)** · operationId `createNotebook` · role `developer` · plan limit `notebooks`

403 when the plan has none, 409 at the plan's count.

**Body**

Schema: [NotebookInput](#schema-notebookinput)

**Answer** `201`

Schema: [Notebook](#schema-notebook)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/observability/notebooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","cells":[{"id":"string","title":"string","query":{}}]}'
```

### `GET /api/v1/orgs/{org}/observability/notebooks/{notebook_id}`

**One notebook (viewer)** · operationId `getNotebook` · role `viewer`

**Answer** `200`

Schema: [Notebook](#schema-notebook)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/observability/notebooks/<notebook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/observability/notebooks/{notebook_id}`

**Replace a notebook's name and cells (developer)** · operationId `updateNotebook` · role `developer`

**Body**

Schema: [NotebookInput](#schema-notebookinput)

**Answer** `200`

Schema: [Notebook](#schema-notebook)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/observability/notebooks/<notebook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","cells":[{"id":"string","title":"string","query":{}}]}'
```

### `DELETE /api/v1/orgs/{org}/observability/notebooks/{notebook_id}`

**Delete a notebook (developer)** · operationId `deleteNotebook` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/observability/notebooks/<notebook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/observability/alerts`

**Alert rules, evaluated at read time in the mock and every minute for real (viewer)** · operationId `listAlerts` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [AlertRule](#schema-alertrule)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/observability/alerts' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/observability/alerts`

**Create an alert rule (developer)** · operationId `createAlert` · role `developer` · plan limit `alerts`

When a rule goes from not firing to firing the control plane writes an `alert.fired` event (add it to EventKind and the notification kinds).

**Body**

Schema: [AlertInput](#schema-alertinput)

**Answer** `201`

Schema: [AlertRule](#schema-alertrule)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/observability/alerts' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","query":{"metric":"string","agg":"string","by":["string"],"filter":[[]]},"window_min":0,"op":"gt","threshold":0}'
```

### `PATCH /api/v1/orgs/{org}/observability/alerts/{alert_id}`

**Turn a rule on or off (developer)** · operationId `updateAlert` · role `developer`

**Body**

Schema: [AlertPatch](#schema-alertpatch)

**Answer** `200`

Schema: [AlertRule](#schema-alertrule)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/observability/alerts/<alert_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false}'
```

### `DELETE /api/v1/orgs/{org}/observability/alerts/{alert_id}`

**Delete an alert rule (developer)** · operationId `deleteAlert` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/observability/alerts/<alert_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## traces

OTLP traces and their search.

**Used by:** Traces.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/traces`

**Spans or traces of a service environment (viewer)** · operationId `listTraces` · role `viewer`

Facet counts for the filter panel come with every answer.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `list` | `spans` \| `traces` |  | Default spans |
| `q` | string |  | Filter text, `key:value` terms and free words |
| `limit` | integer |  |  |
| `status` | string |  | Comma list of span statuses (ok, error); facets are counted before this filter |
| `kind` | string |  | Comma list of span kinds (server, client, internal, producer, consumer) |
| `service` | string |  | Comma list of service names |
| `span` | string |  | Comma list of span names |
| `method` | string |  | Comma list of root HTTP methods |
| `route` | string |  | Comma list of root routes |
| `path` | string |  | Comma list of root paths |

**Answer** `200`

Schema: [TraceList](#schema-tracelist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/traces' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/traces/{trace_id}`

**All spans of one trace (viewer)** · operationId `getTrace` · role `viewer`

**Answer** `200`

Schema: [Trace](#schema-trace)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/traces/<trace_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/tracing/config`

**Where an app sends OTLP traces, and the token to use (viewer)** · operationId `getTracingConfig` · role `viewer`

Every member can read it; the token only lets an app send spans to this service environment.

**Answer** `200`

Schema: [TracingConfig](#schema-tracingconfig)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/tracing/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## firewall

Rules, IP blocks, bots and Attack Mode, staged and published.

**Used by:** Firewall: Overview, Rules, Audit Log, Bot Management, Traffic, Persistent Actions.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/config`

**Live and draft configuration, and what differs (viewer)** · operationId `getFirewallConfig` · role `viewer`

**Answer** `200`

Schema: [FwState](#schema-fwstate)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/config`

**Replace the draft configuration (staged, not live) (developer)** · operationId `putFirewallDraft` · role `developer` · plan limit `firewall`

Counts beyond the plan's rules, rate limits, IP blocks or bypasses are 409.

**Body**

Schema: [FwConfigInput](#schema-fwconfiginput)

**Answer** `200`

Schema: [FwState](#schema-fwstate)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"config":{"rules":[{}],"ip_blocks":[{}],"bypasses":[{}],"bots":{"protection":"off","ai":"allow"},"known_bad_bots":"off"}}'
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/publish`

**Make the draft live (admin)** · operationId `publishFirewall` · role `admin`

Writes a `publish` audit entry and one entry per change.

**Answer** `200`

Schema: [FwState](#schema-fwstate)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/publish' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/discard`

**Throw the draft away (developer)** · operationId `discardFirewallDraft` · role `developer`

**Answer** `200`

Schema: [FwState](#schema-fwstate)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/discard' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/attack-mode`

**Turn Attack Mode on or off (admin)** · operationId `setAttackMode` · role `admin`

`hours` must be 0, 1, 6 or 24 when enabling.

**Body**

Schema: [AttackModeInput](#schema-attackmodeinput)

**Answer** `200`

Schema: [FwState](#schema-fwstate)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/attack-mode' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/traffic`

**Requests by firewall decision, grouped by a dimension (viewer)** · operationId `getFirewallTraffic` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `group` | string |  | ip, country, ua, path, host, rule, as_name…; default ip |
| `action` | string |  | Comma-separated decisions: allowed, denied, challenged, logged, rate_limited |
| `filter` | string |  | Comma-separated `dimension:value` pairs (ip, ua, path, host, as_name, country, rule); every one must match. The value is URL-encoded. |

**Answer** `200`

Schema: [FwTraffic](#schema-fwtraffic)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/traffic' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/bots`

**Bot traffic, verified and unknown (viewer)** · operationId `getFirewallBots` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |

**Answer** `200`

Schema: [FwBots](#schema-fwbots)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/bots' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/audit`

**Firewall changes (viewer)** · operationId `listFirewallAudit` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `kind` | `rule` \| `ip_block` \| `bypass` \| `bots` \| `attack_mode` \| `publish` |  |  |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [FwAuditEntry](#schema-fwauditentry)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/audit' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/persistent-actions`

**IPs persistently denied or challenged (viewer)** · operationId `listPersistentActions` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `type` | `rate_limit` \| `rule` |  |  |
| `action` | `deny` \| `challenge` |  |  |
| `q` | string |  | IP or host contains |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [PersistentAction](#schema-persistentaction)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/persistent-actions' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/service-envs/{service_env_id}/firewall/persistent-actions/{action_id}`

**Stop a persistent action (developer)** · operationId `removePersistentAction` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/firewall/persistent-actions/<action_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## cdn

Cache purge, redirects and routing rules.

**Used by:** CDN: Overview, Caches, Redirects, Routing Rules.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/summary`

**Edge routers, hosts, requests, caching and static assets (viewer)** · operationId `getCdnSummary` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |

**Answer** `200`

Schema: [CdnSummary](#schema-cdnsummary)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/summary' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/purges`

**Purge history (viewer)** · operationId `listPurges` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Purge](#schema-purge)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/purges' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/purge`

**Purge cached content (developer)** · operationId `purgeCache` · role `developer`

kind=all needs `layer` (edge or origin). Tags are case-sensitive, comma-free strings; paths start with /.

**Body**

Schema: [PurgeInput](#schema-purgeinput)

**Answer** `201`

Schema: [Purge](#schema-purge)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/purge' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"kind":"tag"}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/redirects`

**Redirects (viewer)** · operationId `listRedirects` · role `viewer` · plan limit `redirects`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Redirect](#schema-redirect)[] | yes |  |
| `limit` | integer |  | Plan's redirect count |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/redirects' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/redirects`

**Add a redirect (developer)** · operationId `createRedirect` · role `developer` · plan limit `redirects`

409 for a duplicate source or at the plan's limit.

**Body**

Schema: [RedirectInput](#schema-redirectinput)

**Answer** `201`

Schema: [Redirect](#schema-redirect)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/redirects' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"source":"string","destination":"string"}'
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/redirects/import`

**Add many redirects (CSV import) (developer)** · operationId `importRedirects` · role `developer` · plan limit `redirects`

All or nothing: one bad row is 400 and nothing is added.

**Body**

Schema: [RedirectImport](#schema-redirectimport)

**Answer** `201`

| Field | Type | Required | Notes |
|---|---|---|---|
| `added` | integer | yes | Redirects created |
| `skipped` | integer | yes | Rows whose source already had a redirect (or repeated an earlier row) |

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/redirects/import' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"source":"string","destination":"string"}]}'
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/redirects/{redirect_id}`

**Change a redirect (developer)** · operationId `updateRedirect` · role `developer`

**Body**

Schema: [RedirectInput](#schema-redirectinput)

**Answer** `200`

Schema: [Redirect](#schema-redirect)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/redirects/<redirect_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"source":"string","destination":"string"}'
```

### `DELETE /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/redirects/{redirect_id}`

**Delete a redirect (developer)** · operationId `deleteRedirect` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/redirects/<redirect_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes`

**Routing rules, in the order they run (viewer)** · operationId `listRoutingRules` · role `viewer` · plan limit `routing_rules`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [RoutingRule](#schema-routingrule)[] | yes |  |
| `limit` | integer |  | Plan's routing rule count |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes`

**Add a routing rule (developer)** · operationId `createRoutingRule` · role `developer` · plan limit `routing_rules`

**Body**

Schema: [RoutingRuleInput](#schema-routingruleinput)

**Answer** `201`

Schema: [RoutingRule](#schema-routingrule)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","conditions":[[{}]],"actions":[{"action":"string","params":{}}]}'
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes/order`

**Set the order rules run in (developer)** · operationId `reorderRoutingRules` · role `developer`

`ids` must be every rule id exactly once.

**Body**

Schema: [RouteOrder](#schema-routeorder)

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [RoutingRule](#schema-routingrule)[] | yes |  |

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes/order' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ids":["string"]}'
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes/{route_id}`

**Change a rule (also enables or disables it) (developer)** · operationId `updateRoutingRule` · role `developer`

**Body**

Schema: [RoutingRuleInput](#schema-routingruleinput)

**Answer** `200`

Schema: [RoutingRule](#schema-routingrule)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes/<route_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","conditions":[[{}]],"actions":[{"action":"string","params":{}}]}'
```

### `DELETE /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes/{route_id}`

**Delete a rule (developer)** · operationId `deleteRoutingRule` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes/<route_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/cdn/routes/history`

**Who changed routing rules and when (viewer)** · operationId `listRoutingHistory` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [RoutingHistoryEntry](#schema-routinghistoryentry)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/cdn/routes/history' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## analytics

Web Analytics from the request log.

**Used by:** Analytics.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/analytics/config`

**Whether Analytics is switched on (viewer)** · operationId `getAnalyticsConfig` · role `viewer`

**Answer** `200`

Schema: [WebStatsConfig](#schema-webstatsconfig)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/analytics/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/analytics/config`

**Switch Analytics on or off (admin)** · operationId `putAnalyticsConfig` · role `admin` · plan limit `analytics`

402 `plan_required` when the plan does not include it.

**Body**

Schema: [WebStatsConfigInput](#schema-webstatsconfiginput)

**Answer** `200`

Schema: [WebStatsConfig](#schema-webstatsconfig)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/analytics/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/analytics`

**Visitors, page views, bounce rate and the cards under them (viewer)** · operationId `getAnalytics` · role `viewer`

Computed from the edge request log: no script on the page. Bots are left out.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `filter` | string |  | Comma-separated `dimension:value` pairs; every one must match |

**Answer** `200`

Schema: [Analytics](#schema-analytics)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/analytics' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## insights

Speed Insights (real-user web vitals).

**Used by:** Speed Insights.

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/insights/config`

**Whether Insights is switched on (viewer)** · operationId `getInsightsConfig` · role `viewer`

**Answer** `200`

Schema: [WebStatsConfig](#schema-webstatsconfig)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/insights/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/service-envs/{service_env_id}/insights/config`

**Switch Insights on or off (admin)** · operationId `putInsightsConfig` · role `admin` · plan limit `speed_insights`

402 `plan_required` when the plan does not include it.

**Body**

Schema: [WebStatsConfigInput](#schema-webstatsconfiginput)

**Answer** `200`

Schema: [WebStatsConfig](#schema-webstatsconfig)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/insights/config' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false}'
```

### `GET /api/v1/orgs/{org}/service-envs/{service_env_id}/insights`

**Real-user web vitals (viewer)** · operationId `getInsights` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `device` | `desktop` \| `mobile` |  |  |
| `metric` | `res` \| `fcp` \| `lcp` \| `inp` \| `cls` \| `ttfb` |  |  |
| `pct` | `75` \| `90` \| `95` \| `99` |  |  |
| `nav` | `all` \| `hard` \| `soft` |  |  |

**Answer** `200`

Schema: [Insights](#schema-insights)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/service-envs/<service_env_id>/insights' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## storage

Blob stores, their connections and contents.

**Used by:** Storage and the Blob store pages, Observability → Blob.

### `GET /api/v1/orgs/{org}/blob-regions`

**Regions a blob store can live in (viewer)** · operationId `listBlobRegions` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [BlobRegion](#schema-blobregion)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/blob-regions' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/stores`

**Blob stores (of a project, when asked) (viewer)** · operationId `listBlobStores` · role `viewer` · plan limit `blob_stores`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `project` | string |  | Only stores connected to this project |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [BlobStore](#schema-blobstore)[] | yes |  |
| `limit` | integer |  | Plan's store count |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/stores' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/stores`

**Create a blob store (developer)** · operationId `createBlobStore` · role `developer` · plan limit `blob_stores`

400 bad name, region or access; 409 the name is taken (any case) or the plan's count is reached. With `connect`, the store is also connected to the project in one step, and nothing is created if that fails.

**Body**

Schema: [BlobStoreInput](#schema-blobstoreinput)

**Answer** `201`

Schema: [BlobStore](#schema-blobstore)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","region":"string","access":"private"}'
```

### `GET /api/v1/orgs/{org}/stores/{store_id}`

**One store with its connections and usage (viewer)** · operationId `getBlobStore` · role `viewer`

**Answer** `200`

Schema: [BlobStore](#schema-blobstore)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/stores/<store_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/stores/{store_id}`

**Rename a store or change who can read it (admin)** · operationId `updateBlobStore` · role `admin`

Send `name`, `access` or both. Switching to `public` makes every blob readable by anyone with its URL; switching to `private` makes reads need a token or a signed URL.

**Body**

Schema: [BlobStorePatch](#schema-blobstorepatch)

**Answer** `200`

Schema: [BlobStore](#schema-blobstore)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/stores/<store_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","access":"private"}'
```

### `DELETE /api/v1/orgs/{org}/stores/{store_id}`

**Delete a store and its blobs (admin)** · operationId `deleteBlobStore` · role `admin`

400 unless both phrases match. Removes the variables from every connected project.

**Body**

Schema: [BlobStoreDelete](#schema-blobstoredelete)

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/stores/<store_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"confirm":["string"]}'
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/rotate`

**Issue new tokens to every connection (admin)** · operationId `rotateBlobCredentials` · role `admin`

The old token works until `old_token_valid_until` (0 to 30 days).

**Body**

Schema: [BlobRotateInput](#schema-blobrotateinput)

**Answer** `200`

Schema: [BlobRotateResult](#schema-blobrotateresult)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/rotate' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"delay_days":0}'
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/connections`

**Connect a store to a project (developer)** · operationId `connectBlobStore` · role `developer`

Writes these variables into every service of the project that is in one of `environments` (all of them when omitted), in one change. 409 if any name is already set. - `<PREFIX>_STORE_ID`, always. - `<PREFIX>_READ_WRITE_TOKEN` or `<PREFIX>_READ_ONLY_TOKEN` (a secret), unless `token` is false. `token_kind` picks which; the default is `read_write`. - `<PREFIX>_S3_ENDPOINT`, `<PREFIX>_ACCESS_KEY_ID` and `<PREFIX>_SECRET_ACCESS_KEY` (a secret) when `s3` is true. That creates an access key for the connection, so it needs the admin role. Disconnecting revokes the token and key it created.

**Body**

Schema: [BlobConnectionInput](#schema-blobconnectioninput)

**Answer** `201`

Schema: [BlobConnection](#schema-blobconnection)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/connections' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"project_id":"string","prefix":"string"}'
```

### `PATCH /api/v1/orgs/{org}/stores/{store_id}/connections/{connection_id}`

**Change a connection's prefix (developer)** · operationId `renameBlobConnection` · role `developer`

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `prefix` | string | yes |  |

**Answer** `200`

Schema: [BlobConnection](#schema-blobconnection)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/connections/<connection_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"prefix":"string"}'
```

### `DELETE /api/v1/orgs/{org}/stores/{store_id}/connections/{connection_id}`

**Disconnect a store from a project (developer)** · operationId `disconnectBlobStore` · role `developer`

Removes the variables it wrote.

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/connections/<connection_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/stores/{store_id}/credentials`

**S3 access keys and tokens of a store (viewer)** · operationId `listBlobCredentials` · role `viewer`

Secrets are never returned here. Each entry has only a `hint` (the last 4 characters) so people can tell them apart.

**Answer** `200`

Schema: [BlobCredentials](#schema-blobcredentials)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/credentials' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/access-keys`

**Create an S3 access key (admin)** · operationId `createBlobAccessKey` · role `admin`

Returns the secret access key once, in this response. A store may have at most 5 active keys (409).

**Body**

Schema: [BlobAccessKeyInput](#schema-blobaccesskeyinput)

**Answer** `201`

Schema: [BlobAccessKeyCreated](#schema-blobaccesskeycreated)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/access-keys' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string"}'
```

### `DELETE /api/v1/orgs/{org}/stores/{store_id}/access-keys/{key_id}`

**Revoke an S3 access key (admin)** · operationId `revokeBlobAccessKey` · role `admin`

The key stops working at once and stays in the list as `revoked`. 409 if it is already revoked.

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/access-keys/<key_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/tokens`

**Create a store token (developer)** · operationId `createBlobToken` · role `developer`

Returns the token once, in this response. `read_write` tokens can put and delete; `read_only` tokens can only list and read.

**Body**

Schema: [BlobTokenInput](#schema-blobtokeninput)

**Answer** `201`

Schema: [BlobTokenCreated](#schema-blobtokencreated)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/tokens' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"kind":"read_write"}'
```

### `DELETE /api/v1/orgs/{org}/stores/{store_id}/tokens/{token_id}`

**Revoke a store token (developer)** · operationId `revokeBlobToken` · role `developer`

Code that uses it gets 401 from then on. It stays in the list as `revoked`. 409 if it is already revoked.

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/tokens/<token_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/env-local`

**Issue credentials for a local .env file (developer)** · operationId `issueBlobEnvLocal` · role `developer`

Creates a token named `.env.local` (and, when `s3` is true, an access key of the same name, which needs the admin role) and returns the variables ready to paste. The values are shown once; revoke them on the Keys page.

**Body**

Schema: [BlobEnvLocalInput](#schema-blobenvlocalinput)

**Answer** `201`

Schema: [BlobEnvLocal](#schema-blobenvlocal)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/env-local' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"prefix":"string","token_kind":"read_write"}'
```

### `GET /api/v1/orgs/{org}/stores/{store_id}/blobs`

**Blobs one level down (viewer)** · operationId `listBlobs` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `prefix` | string |  |  |
| `q` | string |  | Name or URL contains |

**Answer** `200`

Schema: [BlobListing](#schema-bloblisting)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/blobs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/stores/{store_id}/blobs`

**Add or replace a blob (developer)** · operationId `putBlob` · role `developer`

Two forms. `application/octet-stream`: the body is the file, streamed, named by the `pathname` query parameter, typed by `content_type` (default: guessed from the name). `application/json`: records an object from its metadata (`BlobPutInput`) without bytes. Either replaces an object at the same path. 409 when the plan's storage is full.

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `pathname` | string |  | Where to store the bytes (octet-stream form only) |
| `content_type` | string |  | The object's content type (octet-stream form only) |

**Body**

Schema: [BlobPutInput](#schema-blobputinput)

**Answer** `201`

Schema: [BlobObject](#schema-blobobject)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/blobs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"pathname":"string","size":0}'
```

### `DELETE /api/v1/orgs/{org}/stores/{store_id}/blobs`

**Delete a blob, or a folder when the path ends in / (developer)** · operationId `deleteBlob` · role `developer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `pathname` | string | yes |  |

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/blobs?pathname=<pathname>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/stores/{store_id}/folders`

**Make a folder (developer)** · operationId `createBlobFolder` · role `developer`

**Body**

| Field | Type | Required | Notes |
|---|---|---|---|
| `path` | string | yes |  |

**Answer** `201`

Schema: [BlobObject](#schema-blobobject)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/stores/<store_id>/folders' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"path":"string"}'
```

### `GET /api/v1/orgs/{org}/blob-usage`

**Operations and transfer over time, per store (viewer)** · operationId `getBlobUsage` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |
| `project` | string |  |  |

**Answer** `200`

Schema: [BlobUsage](#schema-blobusage)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/blob-usage' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## sandboxes

Short-lived micro-VMs and their snapshots.

**Used by:** Sandboxes, Snapshots, Observability → Sandboxes.

### `GET /api/v1/orgs/{org}/sandboxes`

**Sandboxes and how many may run at once (viewer)** · operationId `listSandboxes` · role `viewer`

**Answer** `200`

Schema: [SandboxList](#schema-sandboxlist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/sandboxes' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/sandboxes`

**Start a sandbox (developer)** · operationId `createSandbox` · role `developer` · plan limit `sandboxes`

Defaults: Node.js 22, 2 vCPU, 4 GB, 30 minutes (or the snapshot's size). 409 when a running sandbox has the name or the plan's running limit is reached.

**Body**

Schema: [SandboxInput](#schema-sandboxinput)

**Answer** `201`

Schema: [Sandbox](#schema-sandbox)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/sandboxes' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string","runtime":"string","vcpu":0,"memory_gb":0,"timeout_min":0,"repo_url":"string","ref":"string","ports":[0],"snapshot_id":"string","env":[{"key":"string"}]}'
```

### `GET /api/v1/orgs/{org}/sandboxes/{sandbox_id}`

**One sandbox; a running one past its timeout reads as stopped (viewer)** · operationId `getSandbox` · role `viewer`

**Answer** `200`

Schema: [Sandbox](#schema-sandbox)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/sandboxes/{sandbox_id}`

**Delete a sandbox, running or not (developer)** · operationId `deleteSandbox` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/sandboxes/{sandbox_id}/stop`

**Stop a running sandbox (developer)** · operationId `stopSandbox` · role `developer`

**Answer** `200`

Schema: [Sandbox](#schema-sandbox)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/stop' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/sandboxes/{sandbox_id}/env`

**Replace a sandbox's environment variables (developer)** · operationId `setSandboxEnv` · role `developer`

The list is the new whole set. A secret sent without a `value` keeps the value it has; a secret whose key is not in the list is removed. Shells opened after this call see the change; a shell that is already open does not. 400 for a bad or duplicate key, a `TRANSFORM_` prefix, a value over 4096 characters, or more than 20 variables.

**Body**

Schema: [SandboxEnvPut](#schema-sandboxenvput)

**Answer** `200`

Schema: [Sandbox](#schema-sandbox)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/env' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"env":[{"key":"string"}]}'
```

### `POST /api/v1/orgs/{org}/sandboxes/{sandbox_id}/extend`

**Add time to a running sandbox (developer)** · operationId `extendSandbox` · role `developer`

Moves `expires_at` and `timeout_min` forward by `minutes`. 409 when the sandbox is stopped, or when the time left plus `minutes` would pass the plan's `sandbox_max_min` (see `getPlatformLimits`).

**Body**

Schema: [SandboxExtendInput](#schema-sandboxextendinput)

**Answer** `200`

Schema: [Sandbox](#schema-sandbox)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/extend' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"minutes":15}'
```

### `POST /api/v1/orgs/{org}/sandboxes/{sandbox_id}/snapshots`

**Keep the sandbox's filesystem (developer)** · operationId `snapshotSandbox` · role `developer`

**Body**

Schema: [SnapshotInput](#schema-snapshotinput)

**Answer** `201`

Schema: [Snapshot](#schema-snapshot)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/snapshots' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"string"}'
```

### `GET /api/v1/orgs/{org}/sandboxes/{sandbox_id}/logs`

**What happened in a sandbox (viewer)** · operationId `getSandboxLogs` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [SandboxLogLine](#schema-sandboxlogline)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/logs' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/sandboxes/{sandbox_id}/shell-tickets`

**A one-use ticket (30 seconds) for a shell in a running sandbox (developer)** · operationId `createSandboxShellTicket` · role `developer`

`path` is `…/sandboxes/{id}/shell`, a WebSocket speaking `transform.shell.v1`. 409 when stopped.

**Answer** `201`

Schema: [ShellTicket](#schema-shellticket)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/sandboxes/<sandbox_id>/shell-tickets' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/snapshots`

**Snapshots (viewer)** · operationId `listSnapshots` · role `viewer`

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Snapshot](#schema-snapshot)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/snapshots' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `DELETE /api/v1/orgs/{org}/snapshots/{snapshot_id}`

**Delete a snapshot (developer)** · operationId `deleteSnapshot` · role `developer`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/snapshots/<snapshot_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/sandbox-usage`

**Creations, running count and use per sandbox (viewer)** · operationId `getSandboxUsage` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) |  | Start, Unix seconds (default depends on the page) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |

**Answer** `200`

Schema: [SandboxUsage](#schema-sandboxusage)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/sandbox-usage' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## drives

Every service disk in an organization.

**Used by:** Drives.

### `GET /api/v1/orgs/{org}/disks`

**Every service's disk in the organization (viewer)** · operationId `listDisks` · role `viewer`

**Answer** `200`

Schema: [DriveList](#schema-drivelist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/disks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## daemons

A project's always-on services.

**Used by:** Daemons.

### `GET /api/v1/orgs/{org}/projects/{project_id}/daemons`

**A project's container services that run all the time (viewer)** · operationId `listDaemons` · role `viewer`

**Query**

| Name | Type | Required | Notes |
|---|---|---|---|
| `environment` | string |  | Environment name |
| `from` | integer (int64) |  | Start of the window `restarts` counts, Unix seconds (default 12 hours before `to`) |
| `to` | integer (int64) |  | End, Unix seconds (default now); must be after from, else 400 |

**Answer** `200`

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Daemon](#schema-daemon)[] | yes |  |

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/daemons' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## hosts

**Used by:** Operator console (not the dashboard).

### `GET /api/v1/hosts`

**Deploy hosts (platform admin)** · operationId `listHosts` · role `platform_admin`

**Answer** `200`

Schema: [HostList](#schema-hostlist)

```bash
curl -X GET 'https://transform.example/api/v1/hosts' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/hosts/{host_id}`

**A host with what it runs, its latest metrics and recent events (platform admin)** · operationId `getHost` · role `platform_admin`

**Answer** `200`

Schema: [HostDetail](#schema-hostdetail)

```bash
curl -X GET 'https://transform.example/api/v1/hosts/<host_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/hosts/{host_id}/settings`

**Set the labels placement matches on, and the capacity placement plans with (platform admin)** · operationId `updateHost` · role `platform_admin`

**Body**

Schema: [UpdateHostRequest](#schema-updatehostrequest)

**Answer** `200`

Schema: [Host](#schema-host)

```bash
curl -X PATCH 'https://transform.example/api/v1/hosts/<host_id>/settings' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"labels":{},"cpus":0,"mem_total":0,"private_ip":"string"}'
```

### `POST /api/v1/hosts/{host_id}/disable`

**Refuse the host and drop its connection (platform admin)** · operationId `disableHost` · role `platform_admin`

**Answer** `200`

Schema: [Host](#schema-host)

```bash
curl -X POST 'https://transform.example/api/v1/hosts/<host_id>/disable' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/hosts/{host_id}/enable`

**Let a disabled host connect again (platform admin)** · operationId `enableHost` · role `platform_admin`

**Answer** `200`

Schema: [Host](#schema-host)

```bash
curl -X POST 'https://transform.example/api/v1/hosts/<host_id>/enable' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## billing

Plan, checkout, spend limit and invoices.

### `GET /api/v1/orgs/{org}/billing`

**The plan, price, renewal, payment method and billing email (admin)** · operationId `getBilling` · role `admin`

**Answer** `200`

Schema: [Billing](#schema-billing)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/billing' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PATCH /api/v1/orgs/{org}/billing`

**Change the billing email (owner)** · operationId `updateBilling` · role `owner`

**Body**

Schema: [BillingPatch](#schema-billingpatch)

**Answer** `200`

Schema: [Billing](#schema-billing)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/billing' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"billing_email":"string"}'
```

### `POST /api/v1/orgs/{org}/billing/checkout`

**Start a paid plan (owner)** · operationId `startCheckout` · role `owner`

Answers the hosted checkout's `url`; the dashboard sends the browser there and card details never touch Transform. When checkout completes the provider's webhook changes the plan and the browser returns to `/{org}/settings/billing?checkout=success`. 409 when already on that plan.

**Body**

Schema: [CheckoutInput](#schema-checkoutinput)

**Answer** `200`

Schema: [UrlResult](#schema-urlresult)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/billing/checkout' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"plan":"string","interval":"month"}'
```

### `POST /api/v1/orgs/{org}/billing/portal`

**Open the provider's page for the card and invoices (owner)** · operationId `openBillingPortal` · role `owner`

**Answer** `200`

Schema: [UrlResult](#schema-urlresult)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/billing/portal' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/billing/cancel`

**Go back to Hobby (owner)** · operationId `cancelSubscription` · role `owner`

Takes effect now; nothing is refunded. Limits of Hobby apply at once, so what is over them stops being allowed rather than being deleted.

**Answer** `200`

Schema: [Billing](#schema-billing)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/billing/cancel' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/billing/spend`

**Spend limit and alert thresholds (admin)** · operationId `getSpend` · role `admin`

**Answer** `200`

Schema: [SpendSettings](#schema-spendsettings)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/billing/spend' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/billing/spend`

**Set the spend limit and alerts (owner)** · operationId `setSpend` · role `owner`

402 on a plan with no paid usage (Hobby).

**Body**

Schema: [SpendInput](#schema-spendinput)

**Answer** `200`

Schema: [SpendSettings](#schema-spendsettings)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/billing/spend' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"limit_cents":0,"alerts":[50],"pause_at_limit":false}'
```

### `GET /api/v1/orgs/{org}/invoices`

**Invoices, newest first (admin)** · operationId `listInvoices` · role `admin`

**Answer** `200`

Schema: [InvoiceList](#schema-invoicelist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/invoices' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/invoices/{invoice_id}/pdf`

**An invoice as a PDF (admin)** · operationId `getInvoicePdf` · role `admin`

**Answer** `200` the PDF

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/invoices/<invoice_id>/pdf' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## webhooks

Signed HTTP callbacks for organization events.

### `GET /api/v1/orgs/{org}/webhooks`

**Webhooks of the organization (admin)** · operationId `listWebhooks` · role `admin`

**Answer** `200`

Schema: [WebhookList](#schema-webhooklist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/webhooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/webhooks`

**Create a webhook (admin)** · operationId `createWebhook` · role `admin`

`url` must be https. Returns the signing secret once; each delivery carries `X-Transform-Signature: sha256=<hmac of the body>`. At most 10 per organization (409).

**Body**

Schema: [WebhookInput](#schema-webhookinput)

**Answer** `201`

Schema: [WebhookCreated](#schema-webhookcreated)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/webhooks' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"url":"string","events":["deploy.started"]}'
```

### `PATCH /api/v1/orgs/{org}/webhooks/{webhook_id}`

**Turn a webhook on or off, or change what it listens to (admin)** · operationId `updateWebhook` · role `admin`

**Body**

Schema: [WebhookPatch](#schema-webhookpatch)

**Answer** `200`

Schema: [Webhook](#schema-webhook)

```bash
curl -X PATCH 'https://transform.example/api/v1/orgs/acme/webhooks/<webhook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false,"events":["deploy.started"]}'
```

### `DELETE /api/v1/orgs/{org}/webhooks/{webhook_id}`

**Delete a webhook (admin)** · operationId `deleteWebhook` · role `admin`

**Answer** `204` done

```bash
curl -X DELETE 'https://transform.example/api/v1/orgs/acme/webhooks/<webhook_id>' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `POST /api/v1/orgs/{org}/webhooks/{webhook_id}/test`

**Send a ping and record the delivery (admin)** · operationId `testWebhook` · role `admin`

**Answer** `201`

Schema: [WebhookDelivery](#schema-webhookdelivery)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/webhooks/<webhook_id>/test' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `GET /api/v1/orgs/{org}/webhooks/{webhook_id}/deliveries`

**The last 10 deliveries (admin)** · operationId `listWebhookDeliveries` · role `admin`

**Answer** `200`

Schema: [WebhookDeliveryList](#schema-webhookdeliverylist)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/webhooks/<webhook_id>/deliveries' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

## protection

Password or members-only access to non-production deployments.

### `GET /api/v1/orgs/{org}/protection`

**Protection of non-production deployments (admin)** · operationId `getProtection` · role `admin`

**Answer** `200`

Schema: [Protection](#schema-protection)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/protection' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/protection`

**Protect non-production deployments (owner)** · operationId `setProtection` · role `owner`

`members` asks visitors to sign in as a member; `password` asks for a shared password (8 to 64 characters; send it when switching to `password` and when changing it). 402 on a plan without deployment protection.

**Body**

Schema: [ProtectionInput](#schema-protectioninput)

**Answer** `200`

Schema: [Protection](#schema-protection)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/protection' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"mode":"off","shareable_links":false}'
```

### `GET /api/v1/orgs/{org}/projects/{project_id}/protection`

**A project's protection, or that it follows the organization (admin)** · operationId `getProjectProtection` · role `admin`

**Answer** `200`

Schema: [ProjectProtection](#schema-projectprotection)

```bash
curl -X GET 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/protection' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN"
```

### `PUT /api/v1/orgs/{org}/projects/{project_id}/protection`

**Override protection for one project (admin)** · operationId `setProjectProtection` · role `admin`

`inherit` follows the organization.

**Body**

Schema: [ProjectProtectionInput](#schema-projectprotectioninput)

**Answer** `200`

Schema: [ProjectProtection](#schema-projectprotection)

```bash
curl -X PUT 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/protection' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"mode":"inherit"}'
```

### `POST /api/v1/orgs/{org}/projects/{project_id}/protection/links`

**A link that lets one person open a protected deployment without signing in (developer)** · operationId `createProtectionLink` · role `developer`

Not called by the dashboard; the CLI's `transform protection link` mints links. `host` is one of the project's non-production hostnames. The link is good until `expires_at` (`hours`, 1 to 720, default 24). Turning shareable links off revokes every link; turning them back on does not bring old links back. 409 when the deployment is not protected or links are off; 402 on a plan without deployment protection.

**Body**

Schema: [ProtectionLinkInput](#schema-protectionlinkinput)

**Answer** `201`

Schema: [ProtectionLink](#schema-protectionlink)

```bash
curl -X POST 'https://transform.example/api/v1/orgs/acme/projects/<project_id>/protection/links' \
  -H "Authorization: Bearer $TRANSFORM_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"host":"string"}'
```

## Control-plane work by area

What each area asks of the edge routers and the control plane, beyond serving the endpoints above.

| Area | Work |
|---|---|
| Observability, Analytics, Speed Insights, CDN overview | A request log from the edge routers, one row per request: time, host, path, route, method, status, duration, bytes in and out, cache result (HIT, MISS, BYPASS), client IP (hashed or truncated unless the firewall needs it), country, ASN, user agent, bot name and category, referrer, router. Aggregated per minute and by dimension, kept as long as the plan says. |
| Observability notebooks and alerts | Saved queries; alert rules evaluated every minute; an `alert.fired` event (add it to `EventKind` and the notification kinds). |
| Traces | An OTLP/HTTP ingest per service environment (a token per environment), span storage and search, reading a whole trace. |
| Firewall | Rule evaluation in the routers in this order: system rules, Attack Mode, IP blocks, custom rules, bots, managed rulesets. Staged versions of the configuration with publish and discard, rate-limit counters, persistent actions, an audit log. |
| CDN | A cache with purge by tag, path prefix or everything; redirects and routing rules evaluated after the firewall; history of both. |
| Speed Insights | A vitals beacon script served by the edge; p75 to p99 storage per route, device and country. |
| Storage | Blob backends and regions, tokens that can be rotated with an overlap, S3-compatible access keys, request counters, and variables written into a project's services. |
| Sandboxes | Micro-VM images, a clone step, public addresses per exposed port, expiry, snapshots and a shell bridge on top of `internal/microvm`. |
| Drives, Daemons | Nothing new: read-only views over services. |

## Schemas

<a id="schema-problem"></a>
### Problem

| Field | Type | Required | Notes |
|---|---|---|---|
| `type` | string | yes |  |
| `title` | string | yes |  |
| `status` | integer | yes |  |
| `detail` | string |  |  |
| `code` | string |  | Stable machine-readable error code |
| `request_id` | string |  |  |
| `feature` | string |  | For code plan_required: the feature or limit the plan does not allow |
| `required_plan` | string |  | For code plan_required: the smallest plan that allows it, if any |
| `errors` | object[] |  |  |

<a id="schema-planlimits"></a>
### PlanLimits

| Field | Type | Required | Notes |
|---|---|---|---|
| `max_services` | integer | yes | -1 means unlimited |
| `max_instances` | integer | yes | -1 means unlimited |
| `instance_types` | string[] | yes |  |
| `shell` | boolean | yes |  |
| `disk_max_gb` | integer | yes | 0 means no disk |
| `log_retention_days` | integer | yes |  |
| `metrics_retention_days` | integer | yes |  |
| `concurrent_builds` | integer | yes |  |
| `builds_per_day` | integer | yes | builds that may start in 24 hours; -1 means unlimited |
| `max_domains` | integer | yes | custom domains in the whole organization; -1 means unlimited |
| `edge_requests_per_sec` | integer | yes | requests a second the routers serve for the organization together; 0 or -1 means no limit |
| `event_retention_days` | integer | yes | days the timeline and deployment history are kept (older ones are archived, then deleted); 0 or -1 keeps them all |

<a id="schema-plan"></a>
### Plan

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `rank` | integer | yes |  |
| `limits` | [PlanLimits](#schema-planlimits) | yes |  |

<a id="schema-instancetype"></a>
### InstanceType

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `cpu` | number | yes |  |
| `memory_bytes` | integer (int64) | yes |  |

<a id="schema-planstate"></a>
### PlanState

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | [Plan](#schema-plan) | yes |  |
| `features` | map of boolean | yes | Each feature flag and whether this plan includes it |
| `instance_types` | [InstanceType](#schema-instancetype)[] | yes | The instance types this plan may use, smallest first |

<a id="schema-planlist"></a>
### PlanList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Plan](#schema-plan)[] | yes |  |

<a id="schema-setplanrequest"></a>
### SetPlanRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | string | yes |  |

<a id="schema-role"></a>
### Role

Type: `viewer` \| `developer` \| `admin` \| `owner`

<a id="schema-user"></a>
### User

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `username` | string | yes |  |
| `email` | string, nullable |  |  |
| `display_name` | string | yes |  |

<a id="schema-org"></a>
### Org

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `slug` | string | yes |  |
| `name` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `suspended_at` | string (date-time), nullable |  | when the platform suspended the organization; null while it is running |
| `suspended_reason` | string, nullable |  | why, as the platform operator wrote it |

<a id="schema-suspendorgrequest"></a>
### SuspendOrgRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `reason` | string | yes | shown to the organization's members; never put anything private in it |

<a id="schema-orgmembership"></a>
### OrgMembership

| Field | Type | Required | Notes |
|---|---|---|---|
| `org` | [Org](#schema-org) | yes |  |
| `role` | [Role](#schema-role) | yes |  |

<a id="schema-orgmembershiplist"></a>
### OrgMembershipList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [OrgMembership](#schema-orgmembership)[] | yes |  |

<a id="schema-me"></a>
### Me

| Field | Type | Required | Notes |
|---|---|---|---|
| `user` | [User](#schema-user) | yes |  |
| `orgs` | [OrgMembership](#schema-orgmembership)[] | yes |  |
| `auth_method` | `session` \| `jwt` \| `api_key` | yes |  |
| `is_platform_admin` | boolean | yes |  |
| `github` | object |  | The GitHub account linked to this person; null when none is. Importing a repository needs one (link it at /auth/github/link). |
| `default_org` | string, nullable |  | Slug of the team the dashboard opens first; null opens the first team in the list. |
| `csrf_token` | string |  | Present for cookie sessions. Send it as X-CSRF-Token on unsafe requests. |

<a id="schema-createorgrequest"></a>
### CreateOrgRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `slug` | string | yes | Part of every hostname of the organization's services, so it is a DNS label. |
| `name` | string | yes |  |

<a id="schema-member"></a>
### Member

| Field | Type | Required | Notes |
|---|---|---|---|
| `user_id` | string (uuid) | yes |  |
| `username` | string | yes |  |
| `email` | string, nullable |  | Only visible to admins and owners |
| `display_name` | string | yes |  |
| `role` | [Role](#schema-role) | yes |  |
| `joined_at` | string (date-time) | yes |  |

<a id="schema-memberlist"></a>
### MemberList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Member](#schema-member)[] | yes |  |

<a id="schema-addmemberrequest"></a>
### AddMemberRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `email` | string | yes |  |
| `role` | [Role](#schema-role) | yes |  |

<a id="schema-updatememberrequest"></a>
### UpdateMemberRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `role` | [Role](#schema-role) | yes |  |

<a id="schema-project"></a>
### Project

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `provider` | `github` | yes |  |
| `full_name` | string | yes |  |
| `default_branch` | string | yes |  |
| `config_path` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `display_name` | string, nullable |  | A name of your own; null uses the repository's |
| `commit_checks` | boolean |  | Whether pushed commits get a check run on GitHub |

<a id="schema-updateprojectrequest"></a>
### UpdateProjectRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `display_name` | string |  | Empty goes back to the repository's name |
| `commit_checks` | boolean |  |  |

<a id="schema-protectionbypass"></a>
### ProtectionBypass

| Field | Type | Required | Notes |
|---|---|---|---|
| `secret` | string | yes | Shown once |

<a id="schema-usagehistory"></a>
### UsageHistory

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | object[] | yes |  |

<a id="schema-teamtoken"></a>
### TeamToken

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `owner` | string | yes |  |
| `hint` | string | yes |  |
| `scoped` | boolean | yes | Limited to this team, so the team may delete it |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time), nullable |  |  |
| `expires_at` | string (date-time), nullable |  |  |

<a id="schema-security"></a>
### Security

| Field | Type | Required | Notes |
|---|---|---|---|
| `require_verified_commits` | boolean | yes |  |
| `tokens_revoked_at` | string (date-time), nullable |  |  |
| `tokens` | [TeamToken](#schema-teamtoken)[] | yes |  |

<a id="schema-updatesecurityrequest"></a>
### UpdateSecurityRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `require_verified_commits` | boolean | yes |  |

<a id="schema-logdrain"></a>
### LogDrain

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `url` | string | yes |  |
| `hint` | string | yes |  |
| `projects` | string (uuid)[] | yes | Empty means every project |
| `created_at` | string (date-time) | yes |  |
| `last_sent_at` | string (date-time), nullable |  |  |
| `last_error` | string, nullable |  |  |

<a id="schema-logdrainlist"></a>
### LogDrainList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [LogDrain](#schema-logdrain)[] | yes |  |

<a id="schema-createlogdrainrequest"></a>
### CreateLogDrainRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `url` | string | yes |  |
| `projects` | string (uuid)[] |  |  |

<a id="schema-createdlogdrain"></a>
### CreatedLogDrain

| Field | Type | Required | Notes |
|---|---|---|---|
| `drain` | [LogDrain](#schema-logdrain) | yes |  |
| `secret` | string | yes | Signs every batch; shown once |

<a id="schema-updatehostrequest"></a>
### UpdateHostRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `labels` | map of string |  |  |
| `cpus` | integer, nullable |  |  |
| `mem_total` | integer (int64), nullable |  |  |
| `private_ip` | string, nullable |  |  |

<a id="schema-updateenvironmentrequest"></a>
### UpdateEnvironmentRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string |  |  |
| `branch` | string |  |  |
| `auto_deploy` | boolean |  | false holds back what is pushed to the branch; deploy by hand |
| `host_selector` | map of string |  | Hosts must carry all of these labels |

<a id="schema-deployprojectrequest"></a>
### DeployProjectRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `environment` | string | yes |  |
| `force` | boolean |  |  |
| `sha` | string |  | Deploy this commit instead of the branch head. It must be in the branch's history. |
| `services` | string[] |  | Only these services; the others are left alone. |

<a id="schema-deployprojectresponse"></a>
### DeployProjectResponse

| Field | Type | Required | Notes |
|---|---|---|---|
| `push_id` | string (uuid) | yes |  |
| `sha` | string | yes |  |

<a id="schema-deployhook"></a>
### DeployHook

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `environment` | string | yes |  |
| `hint` | string | yes | The last characters of the token, to tell hooks apart |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time), nullable |  |  |

<a id="schema-deployhooklist"></a>
### DeployHookList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [DeployHook](#schema-deployhook)[] | yes |  |

<a id="schema-createdeployhookrequest"></a>
### CreateDeployHookRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `environment` | string | yes |  |

<a id="schema-createddeployhook"></a>
### CreatedDeployHook

| Field | Type | Required | Notes |
|---|---|---|---|
| `hook` | [DeployHook](#schema-deployhook) | yes |  |
| `url` | string | yes | The address to call (POST). It is shown only now. |

<a id="schema-serviceenv"></a>
### ServiceEnv

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `service_id` | string (uuid) | yes |  |
| `service_name` | string | yes |  |
| `service_type` | `container` \| `static` | yes |  |
| `service_status` | `active` \| `orphaned` | yes |  |
| `environment_id` | string (uuid) | yes |  |
| `environment_name` | string | yes |  |
| `env_version` | integer (int64) | yes |  |
| `deployed_sha` | string, nullable |  |  |
| `deployed_release_key` | string, nullable |  |  |
| `current_build_id` | string (uuid), nullable |  |  |
| `current_deployment_id` | string (uuid), nullable |  |  |
| `host` | string, nullable |  | Name of the host it runs on |
| `port` | integer, nullable |  | Host port of the running container |
| `suspended` | boolean |  | Stopped by a person: it answers 503 and takes no deployments until resumed |
| `sleeping` | boolean |  | Asleep: idle past `run.sleep.after`, nothing running, and the next request wakes it. Never true for a static service. |
| `slept_at` | string (date-time), nullable |  | When it fell asleep; null while awake. |
| `deleted` | boolean |  | Deleted: not listed unless asked for, not deployed by pushes, can be restored |

<a id="schema-serviceenvlist"></a>
### ServiceEnvList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [ServiceEnv](#schema-serviceenv)[] | yes |  |

<a id="schema-deployment"></a>
### Deployment

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `service_env_id` | string (uuid) | yes |  |
| `build_id` | string (uuid) | yes |  |
| `push_id` | string (uuid), nullable |  |  |
| `trigger` | `push` \| `manual` \| `rollback` \| `env_change` \| `scale` | yes |  |
| `status` | `pending` \| `in_progress` \| `succeeded` \| `failed` \| `canceled` \| `superseded` \| `skipped` | yes |  |
| `error` | string, nullable |  |  |
| `sha` | string | yes |  |
| `force` | boolean | yes |  |
| `cancel_requested` | boolean | yes |  |
| `created_at` | string (date-time) | yes |  |
| `started_at` | string (date-time), nullable |  |  |
| `finished_at` | string (date-time), nullable |  |  |

<a id="schema-deploymentlist"></a>
### DeploymentList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Deployment](#schema-deployment)[] | yes |  |

<a id="schema-deploymenttarget"></a>
### DeploymentTarget

| Field | Type | Required | Notes |
|---|---|---|---|
| `instance` | integer | yes | Which copy of the service this is, from 0. |
| `kept` | boolean | yes | The instance already ran this release and was left as it was. |
| `host_id` | string (uuid) | yes |  |
| `host_name` | string | yes |  |
| `status` | string | yes |  |
| `port` | integer, nullable |  |  |
| `error_code` | string, nullable |  |  |
| `detail` | string, nullable |  |  |
| `log_tail` | string, nullable |  | The last output of the container when it failed |
| `finished_at` | string (date-time), nullable |  |  |

<a id="schema-deploymentevent"></a>
### DeploymentEvent

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | integer (int64) | yes |  |
| `kind` | string | yes |  |
| `message` | string | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-deploymentdetail"></a>
### DeploymentDetail

| Field | Type | Required | Notes |
|---|---|---|---|
| `deployment` | [Deployment](#schema-deployment) | yes |  |
| `targets` | [DeploymentTarget](#schema-deploymenttarget)[] | yes |  |
| `events` | [DeploymentEvent](#schema-deploymentevent)[] | yes |  |

<a id="schema-createdeploymentrequest"></a>
### CreateDeploymentRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `build_id` | string (uuid), nullable |  |  |

<a id="schema-envvar"></a>
### EnvVar

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `secret` | boolean | yes |  |
| `value` | string, nullable |  | Null for secrets, always |
| `updated_at` | string (date-time) | yes |  |
| `updated_by` | string |  | Who set it last, when known |

<a id="schema-envstate"></a>
### EnvState

| Field | Type | Required | Notes |
|---|---|---|---|
| `version` | integer (int64) | yes | Counts changes to the variables. |
| `deployed_version` | integer (int64), nullable |  | The version the live deployment was started with; null when nothing is deployed. Less than `version` means the running service does not have the latest values yet. |
| `vars` | [EnvVar](#schema-envvar)[] | yes |  |
| `shared` | object[] |  | The team's shared variables this service also gets (its own win over them) |

<a id="schema-sharedenvvar"></a>
### SharedEnvVar

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `secret` | boolean | yes |  |
| `value` | string, nullable |  | Null for secrets, always |
| `projects` | string (uuid)[] | yes |  |
| `updated_at` | string (date-time) | yes |  |
| `updated_by` | string |  |  |

<a id="schema-sharedenvlist"></a>
### SharedEnvList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [SharedEnvVar](#schema-sharedenvvar)[] | yes |  |

<a id="schema-setsharedenvrequest"></a>
### SetSharedEnvRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `value` | string |  | Leave out to keep the current value |
| `secret` | boolean | yes |  |
| `projects` | string (uuid)[] | yes |  |

<a id="schema-envwarninglist"></a>
### EnvWarningList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | object[] | yes |  |

<a id="schema-updatedomainrequest"></a>
### UpdateDomainRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `redirect_to` | string, nullable | yes | A verified hostname of the same service, or null to serve again |

<a id="schema-envset"></a>
### EnvSet

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `value` | string | yes |  |
| `secret` | boolean |  |  |

<a id="schema-updateenvrequest"></a>
### UpdateEnvRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `set` | [EnvSet](#schema-envset)[] |  |  |
| `unset` | string[] |  |  |

<a id="schema-environment"></a>
### Environment

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `branch` | string | yes |  |
| `auto_deploy` | boolean |  |  |
| `host_selector` | map of string |  |  |

<a id="schema-build"></a>
### Build

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `service_id` | string (uuid) | yes |  |
| `status` | `queued` \| `running` \| `succeeded` \| `failed` \| `canceled` | yes |  |
| `sha` | string | yes |  |
| `content_key` | string | yes |  |
| `image` | string, nullable |  | Registry reference by digest, for a container build that succeeded |
| `image_digest` | string, nullable |  |  |
| `image_size` | integer (int64), nullable |  |  |
| `artifact_sha256` | string, nullable |  | Digest of a static site's archive |
| `artifact_size` | integer (int64), nullable |  |  |
| `failure` | `build` \| `timeout` \| `oom` \| `disk` \| `limit` \| `source` \| `config` \| `internal` |  |  |
| `error` | string, nullable |  |  |
| `attempts` | integer | yes |  |
| `cancel_requested` | boolean | yes |  |
| `log_bytes` | integer (int64) | yes |  |
| `log_truncated` | boolean | yes |  |
| `created_at` | string (date-time) | yes |  |
| `started_at` | string (date-time), nullable |  |  |
| `finished_at` | string (date-time), nullable |  |  |

<a id="schema-buildlist"></a>
### BuildList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Build](#schema-build)[] | yes |  |

<a id="schema-service"></a>
### Service

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `type` | `container` \| `static` | yes |  |
| `status` | `active` \| `orphaned` | yes |  |

<a id="schema-projectdetail"></a>
### ProjectDetail

| Field | Type | Required | Notes |
|---|---|---|---|
| `project` | [Project](#schema-project) | yes |  |
| `environments` | [Environment](#schema-environment)[] | yes |  |
| `services` | [Service](#schema-service)[] | yes |  |

<a id="schema-projectlist"></a>
### ProjectList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Project](#schema-project)[] | yes |  |
| `next_cursor` | string, nullable |  |  |

<a id="schema-githubinstallation"></a>
### GitHubInstallation

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `account_login` | string | yes |  |
| `account_type` | `User` \| `Organization` | yes |  |
| `state` | `active` \| `suspended` | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-githubinstallationlist"></a>
### GitHubInstallationList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [GitHubInstallation](#schema-githubinstallation)[] | yes |  |
| `connect_path` | string | yes | Navigate a signed-in browser here to install the GitHub App |

<a id="schema-githubrepo"></a>
### GitHubRepo

| Field | Type | Required | Notes |
|---|---|---|---|
| `repo_id` | integer (int64) | yes |  |
| `full_name` | string | yes |  |
| `default_branch` | string | yes |  |
| `private` | boolean | yes |  |
| `archived` | boolean | yes |  |
| `project_id` | string (uuid), nullable |  | Set when the repository is already a project of this organization |

<a id="schema-githubrepolist"></a>
### GitHubRepoList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [GitHubRepo](#schema-githubrepo)[] | yes |  |

<a id="schema-githubrepoconfig"></a>
### GitHubRepoConfig

| Field | Type | Required | Notes |
|---|---|---|---|
| `found` | boolean | yes | Whether the file exists on the default branch |
| `path` | string | yes |  |
| `services` | object[] | yes |  |
| `errors` | string[] | yes | Why the file cannot be used, each with its line when known |

<a id="schema-importprojectrequest"></a>
### ImportProjectRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `installation_id` | string (uuid) | yes |  |
| `repo_id` | integer (int64) | yes |  |
| `config_path` | string |  | Where transform.yaml is, relative to the repository root. Defaults to transform.yaml. |

<a id="schema-importedproject"></a>
### ImportedProject

| Field | Type | Required | Notes |
|---|---|---|---|
| `project` | [Project](#schema-project) | yes |  |
| `environments` | [Environment](#schema-environment)[] | yes |  |
| `push_id` | string (uuid), nullable |  | The first resolve, started from the branch head. Null for an empty repository. |

<a id="schema-createenvironmentrequest"></a>
### CreateEnvironmentRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `branch` | string | yes |  |
| `host_selector` | map of string |  |  |

<a id="schema-decision"></a>
### Decision

| Field | Type | Required | Notes |
|---|---|---|---|
| `service` | string | yes |  |
| `environment` | string | yes |  |
| `outcome` | `build` \| `redeploy` \| `skip` \| `error` | yes | `error`: the service was not built or deployed; `reason` says why (for example a limit of the plan) |
| `reason` | string | yes |  |
| `build_id` | string (uuid), nullable |  |  |
| `base_sha` | string, nullable |  | The commit the explanation was computed against |
| `matched_files` | map of  |  | The watched files that decided it (display only; the content key decides). |

<a id="schema-push"></a>
### Push

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `seq` | integer (int64) | yes |  |
| `ref` | string | yes |  |
| `before_sha` | string | yes |  |
| `after_sha` | string | yes |  |
| `pusher` | string | yes |  |
| `message` | string | yes |  |
| `status` | `received` \| `resolving` \| `resolved` \| `ignored` \| `failed` | yes |  |
| `source` | `webhook` \| `import` \| `manual` | yes |  |
| `note` | string, nullable |  | Why a push was ignored |
| `error` | string, nullable |  | Why resolving failed |
| `received_at` | string (date-time) | yes |  |
| `decisions` | [Decision](#schema-decision)[] | yes |  |

<a id="schema-pushlist"></a>
### PushList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Push](#schema-push)[] | yes |  |
| `next_cursor` | string, nullable |  |  |

<a id="schema-domain"></a>
### Domain

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `hostname` | string | yes |  |
| `kind` | `platform` \| `custom` | yes |  |
| `verified` | boolean | yes |  |
| `url` | string |  | Where the service is reached (verified names only) |
| `dns` | [DomainDNS](#schema-domaindns) |  |  |
| `created_at` | string (date-time) | yes |  |
| `verified_at` | string (date-time), nullable |  |  |
| `redirect_to` | string, nullable |  | The hostname this one redirects to |

<a id="schema-domaindns"></a>
### DomainDNS

What to publish in DNS for an unverified custom hostname.

| Field | Type | Required | Notes |
|---|---|---|---|
| `txt_name` | string | yes |  |
| `txt_value` | string | yes |  |
| `cname_target` | string | yes | Point the hostname here (a CNAME, or an ALIAS/ANAME at the apex) |

<a id="schema-domainlist"></a>
### DomainList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Domain](#schema-domain)[] | yes |  |

<a id="schema-createdomainrequest"></a>
### CreateDomainRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `hostname` | string | yes |  |

<a id="schema-host"></a>
### Host

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `agent_id` | string | yes |  |
| `status` | `pending` \| `online` \| `offline` \| `disabled` | yes |  |
| `agent_version` | string | yes |  |
| `hostname` | string | yes |  |
| `capabilities` | string[] | yes |  |
| `mem_total` | integer (int64), nullable |  |  |
| `cpus` | integer, nullable |  |  |
| `private_ip` | string, nullable |  |  |
| `labels` | map of string |  |  |
| `overrides` | `cpus` \| `mem_total` \| `private_ip` \| `labels`[] |  | Fields an administrator set by hand; the host's own report does not replace them. |
| `last_seen_at` | string (date-time), nullable |  |  |
| `cert_expires_at` | string (date-time), nullable |  |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-hostlist"></a>
### HostList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Host](#schema-host)[] | yes |  |

<a id="schema-hostapp"></a>
### HostApp

| Field | Type | Required | Notes |
|---|---|---|---|
| `app` | string | yes |  |
| `image` | string | yes |  |
| `state` | string | yes |  |

<a id="schema-hostevent"></a>
### HostEvent

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | integer (int64) | yes |  |
| `kind` | string | yes |  |
| `detail` | map of  | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-hostdetail"></a>
### HostDetail

| Field | Type | Required | Notes |
|---|---|---|---|
| `host` | [Host](#schema-host) | yes |  |
| `apps` | [HostApp](#schema-hostapp)[] | yes |  |
| `metrics` | map of  |  | The latest sample, as the agent reported it |
| `metrics_at` | string (date-time), nullable |  |  |
| `events` | [HostEvent](#schema-hostevent)[] | yes |  |

<a id="schema-auditentry"></a>
### AuditEntry

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | integer (int64) | yes |  |
| `actor_user_id` | string (uuid), nullable |  |  |
| `actor_name` | string |  | The person's name when the actor is one |
| `actor_kind` | `user` \| `api_key` \| `system` | yes |  |
| `action` | string | yes |  |
| `target_kind` | string | yes |  |
| `target_id` | string | yes |  |
| `metadata` | map of  | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-settingvalue"></a>
### SettingValue

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `kind` | `string` \| `int` \| `number` \| `bool` | yes |  |
| `doc` | string | yes |  |
| `value` | string | yes | What is in force; empty when nothing sets it |
| `from` | `override` \| `transform.yaml` \| `default` | yes |  |
| `file` | string |  | What transform.yaml says, when an override replaces it |

<a id="schema-servicesettings"></a>
### ServiceSettings

| Field | Type | Required | Notes |
|---|---|---|---|
| `service_env_id` | string (uuid) | yes |  |
| `version` | integer (int64) | yes | Counts edits; 0 when nothing was ever overridden |
| `settings` | [SettingValue](#schema-settingvalue)[] | yes |  |
| `overrides` | map of string | yes |  |

<a id="schema-updatesettingsrequest"></a>
### UpdateSettingsRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `set` | map of string |  |  |
| `unset` | string[] |  |  |

<a id="schema-updatesettingsresponse"></a>
### UpdateSettingsResponse

| Field | Type | Required | Notes |
|---|---|---|---|
| `settings` | [ServiceSettings](#schema-servicesettings) | yes |  |
| `push_id` | string (uuid), nullable |  | The push that applies the change (follow it like a deploy's); null when nothing is deployed yet |

<a id="schema-createshellticketrequest"></a>
### CreateShellTicketRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `instance` | integer |  | Which copy of the service (default 0). |

<a id="schema-shellticket"></a>
### ShellTicket

| Field | Type | Required | Notes |
|---|---|---|---|
| `ticket` | string | yes | Shown once. Present it to the shell connection. |
| `expires_at` | string (date-time) | yes |  |
| `instance` | integer | yes |  |
| `path` | string | yes | The WebSocket path to connect to; add `?ticket=` and the ticket. |

<a id="schema-connectinfo"></a>
### ConnectInfo

| Field | Type | Required | Notes |
|---|---|---|---|
| `service` | string | yes |  |
| `environment` | string | yes |  |
| `type` | `container` \| `static` | yes |  |
| `deployed` | boolean | yes |  |
| `url` | string, nullable |  | Where the service is reached (its platform name, else its first verified domain). |
| `port` | integer, nullable |  | The port the container listens on. |
| `protocol` | string, nullable |  | What it speaks on that port. |
| `domains` | [Domain](#schema-domain)[] | yes |  |
| `deploy_hooks` | [DeployHook](#schema-deployhook)[] |  | The environment's deploy hooks; null for roles that may not see them. |
| `deploy_hook_url` | string, nullable |  | What a hook's address looks like, with the token left for the person who created it to fill in. |
| `snippets` | [ConnectSnippet](#schema-connectsnippet)[] | yes |  |

<a id="schema-diskstate"></a>
### DiskState

| Field | Type | Required | Notes |
|---|---|---|---|
| `attached` | boolean | yes | Whether the service is configured to have a disk. |
| `origin` | `transform.yaml` \| `override` |  | Where the disk is configured. |
| `mount_path` | string, nullable |  |  |
| `size_bytes` | integer (int64), nullable |  | What the disk may hold. |
| `used_bytes` | integer (int64), nullable |  | What it holds, as last measured by its host. |
| `used_at` | string (date-time), nullable |  |  |
| `host` | string, nullable |  | The host the data lives on. A service with a disk cannot move to another. |
| `status` | `active` \| `removing` \| `removed` |  | The data's state; absent when there never was a disk. |
| `delete_after` | string (date-time), nullable |  | When the data is deleted; set while the disk is detached. |
| `warning` | `nearly_full` \| `full` |  |  |
| `driver` | string | yes | How the host stores it: local (a Docker volume). |
| `limit` | `soft` \| `hard` | yes | soft: the size is measured and warned about, not enforced by the host. |

<a id="schema-connectsnippet"></a>
### ConnectSnippet

| Field | Type | Required | Notes |
|---|---|---|---|
| `title` | string | yes |  |
| `command` | string | yes |  |

<a id="schema-instancesstate"></a>
### InstancesState

| Field | Type | Required | Notes |
|---|---|---|---|
| `instance_type` | string, nullable |  | The size, when the service has one. |
| `cpu` | number, nullable |  | Cores each instance may use, when limited. |
| `memory_bytes` | integer (int64), nullable |  |  |
| `deployed` | integer | yes | How many instances the live release runs. |
| `desired` | integer, nullable |  | How many the deployment in progress is moving to. |
| `deployment_id` | string (uuid), nullable |  | The deployment changing the instances, if any. |
| `instances` | [ServiceInstance](#schema-serviceinstance)[] | yes |  |
| `sleep` | [SleepState](#schema-sleepstate) |  |  |

<a id="schema-sleepstate"></a>
### SleepState

How the service sleeps and wakes. Absent for a static service.

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean | yes | Whether it sleeps when idle (`run.sleep.enabled`). Always true on a plan without always-on. |
| `after_min` | integer | yes | Idle minutes before it sleeps (`run.sleep.after`). |
| `sleeping` | boolean | yes |  |
| `slept_at` | string (date-time), nullable | yes |  |
| `wake_p50_ms` | integer, nullable | yes | Median time to wake over the last 24 hours, in milliseconds; null when it has not woken. |
| `wakes_24h` | integer | yes | How many times it woke in the last 24 hours. |

<a id="schema-serviceinstance"></a>
### ServiceInstance

| Field | Type | Required | Notes |
|---|---|---|---|
| `instance` | integer | yes |  |
| `app` | string | yes | The container's name on its host. |
| `host` | string | yes |  |
| `host_id` | string (uuid) | yes |  |
| `port` | integer, nullable |  |  |
| `state` | string | yes | running, draining (being replaced), stopped, sleeping (paused until the next request), unknown (the host has not reported it yet) or host_offline. It is what the host last said: the containers it listed when it connected, and the readings it sends while they run.  |
| `draining` | boolean | yes |  |
| `running_since` | string (date-time), nullable |  | When the release it runs was started. |
| `restarts` | integer, nullable |  |  |
| `cpu_pct` | number, nullable |  |  |
| `memory_bytes` | integer (int64), nullable |  |  |

<a id="schema-metricseriesname"></a>
### MetricSeriesName

A series a query can ask for. The list grows with the platform.

Type: `cpu` \| `memory` \| `memory_limit` \| `network_rx` \| `network_tx` \| `restarts` \| `requests` \| `status_2xx` \| `status_3xx` \| `status_4xx` \| `status_5xx` \| `latency_p50` \| `latency_p95` \| `latency_p99` \| `wake_p50` \| `wake_p95` \| `wakes`

<a id="schema-metricseries"></a>
### MetricSeries

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | [MetricSeriesName](#schema-metricseriesname) | yes |  |
| `unit` | string | yes | percent, bytes, bytes_per_second, per_second, count or seconds |
| `points` | number (double), nullable[][] | yes |  |

<a id="schema-metricsresult"></a>
### MetricsResult

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes |  |
| `to` | integer (int64) | yes |  |
| `step_seconds` | integer | yes |  |
| `resolution_seconds` | integer | yes | 0 for what was measured, 60 or 3600 for rollups |
| `series` | [MetricSeries](#schema-metricseries)[] | yes |  |

<a id="schema-eventkind"></a>
### EventKind

What happened. The list grows with the platform; clients should show an unknown kind rather than fail.

Type: `deploy.started` \| `deploy.succeeded` \| `deploy.failed` \| `deploy.canceled` \| `deploy.skipped` \| `org.plan_changed` \| `org.suspended` \| `org.resumed` \| `settings.changed` \| `service.suspended` \| `service.resumed` \| `service.deleted` \| `service.restored` \| `instance.crashed` \| `instance.oom` \| `instance.restarted` \| `instance.unhealthy` \| `disk.nearly_full` \| `disk.full` \| `disk.host_unavailable` \| `disk.removed` \| `shell.opened` \| `shell.closed` \| `alert.fired`

<a id="schema-event"></a>
### Event

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | integer (int64) | yes |  |
| `kind` | [EventKind](#schema-eventkind) | yes |  |
| `project_id` | string (uuid), nullable |  |  |
| `service_env_id` | string (uuid), nullable |  |  |
| `actor_kind` | `user` \| `api_key` \| `system` | yes |  |
| `actor_id` | string (uuid), nullable |  |  |
| `actor_name` | string |  |  |
| `payload` | map of  | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-eventlist"></a>
### EventList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Event](#schema-event)[] | yes |  |
| `next_cursor` | string, nullable |  |  |

<a id="schema-auditlist"></a>
### AuditList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [AuditEntry](#schema-auditentry)[] | yes |  |
| `next_cursor` | string, nullable |  |  |

<a id="schema-condition"></a>
### Condition

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `attr` | string | yes | Attribute id, e.g. path, method, ip, country, header |
| `op` | string | yes | eq, neq, in, nin, contains, ncontains, starts, ends, regex, exists |
| `value` | string | yes |  |
| `key` | string |  | Header, query or cookie name, for attributes that take one |

<a id="schema-conditiongroups"></a>
### ConditionGroups

Groups are ORed; the conditions inside a group are ANDed

Type: [Condition](#schema-condition)[][]

<a id="schema-actionvalue"></a>
### ActionValue

| Field | Type | Required | Notes |
|---|---|---|---|
| `action` | string | yes | Firewall: log, deny, challenge, bypass, ratelimit, redirect. Routing rules: rewrite, redirect, status, response_header, request_header, request_query. |
| `params` | map of string | yes |  |

<a id="schema-orgusage"></a>
### OrgUsage

| Field | Type | Required | Notes |
|---|---|---|---|
| `services` | integer | yes |  |
| `instances` | integer | yes |  |
| `domains` | integer | yes |  |
| `builds_today` | integer | yes |  |
| `concurrent_builds` | integer | yes |  |
| `largest_disk_bytes` | integer (int64) | yes |  |
| `as_of` | string (date-time) | yes |  |

<a id="schema-platformlimits"></a>
### PlatformLimits

| Field | Type | Required | Notes |
|---|---|---|---|
| `firewall` | object | yes |  |
| `routing_rules` | integer | yes |  |
| `redirects` | integer | yes |  |
| `notebooks` | integer | yes |  |
| `alerts` | integer | yes |  |
| `blob_stores` | integer | yes |  |
| `sandboxes` | integer | yes | Sandboxes that may run at once |
| `pro_ranges` | boolean | yes | Time ranges up to 24 hours |
| `observability_plus` | boolean | yes | Ranges up to 30 days and custom queries |
| `analytics` | boolean | yes |  |
| `speed_insights` | boolean | yes |  |
| `always_on` | boolean | yes | May turn `run.sleep.enabled` off, so services stay awake |
| `sleep_after_max_min` | integer | yes | The longest `run.sleep.after`, in minutes |
| `deployment_protection` | boolean | yes | May protect non-production deployments with a password or members-only access |
| `sandbox_max_min` | integer | yes | The longest a sandbox may run, in minutes, counting every extension |

<a id="schema-platformlimitsresponse"></a>
### PlatformLimitsResponse

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | string | yes |  |
| `limits` | [PlatformLimits](#schema-platformlimits) | yes |  |

<a id="schema-edgebucket"></a>
### EdgeBucket

| Field | Type | Required | Notes |
|---|---|---|---|
| `t` | integer (int64) | yes |  |
| `requests` | integer (int64) | yes |  |
| `s2xx` | integer (int64) | yes |  |
| `s3xx` | integer (int64) | yes |  |
| `s4xx` | integer (int64) | yes |  |
| `s5xx` | integer (int64) | yes |  |
| `hit` | integer (int64) | yes |  |
| `miss` | integer (int64) | yes |  |
| `bypass` | integer (int64) | yes |  |
| `bytes_out` | integer (int64) | yes |  |
| `bytes_in` | integer (int64) | yes |  |

<a id="schema-edgegrouprow"></a>
### EdgeGroupRow

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `ref` | string |  | For group=service: the service environment id |
| `project_id` | string |  |  |
| `requests` | integer (int64) | yes |  |
| `errors` | integer (int64) | yes |  |
| `cached` | integer (int64) | yes |  |
| `miss` | integer (int64) | yes |  |
| `bypass` | integer (int64) | yes |  |
| `bytes_out` | integer (int64) | yes |  |
| `bytes_in` | integer (int64) | yes |  |
| `p75_ms` | number (double) | yes |  |
| `series` | integer (int64)[] | yes | Twelve counts across the range |

<a id="schema-edgesummary"></a>
### EdgeSummary

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `step` | integer | yes | Seconds per bucket |
| `total` | integer (int64) | yes |  |
| `series` | [EdgeBucket](#schema-edgebucket)[] | yes |  |
| `group` | string | yes |  |
| `groups` | [EdgeGroupRow](#schema-edgegrouprow)[] | yes |  |
| `environments` | string[] |  | Observability summary only: environment names in scope |

<a id="schema-queryspec"></a>
### QuerySpec

| Field | Type | Required | Notes |
|---|---|---|---|
| `metric` | string | yes | requests, errors (5xx), latency (ms), bytes_out, bytes_in, cache_hits |
| `agg` | string | yes | sum for counts and bytes; avg, min, max, p75, p95, p99 for latency |
| `by` | string[] | yes | service, route, path, host, method, status, cache, country, as_name, ua, bot, referrer, router, ip |
| `filter` | [ConditionGroups](#schema-conditiongroups) | yes |  |
| `service_env` | string |  |  |
| `env` | string |  |  |

<a id="schema-queryrequest"></a>
### QueryRequest

| Field | Type | Required | Notes |
|---|---|---|---|
| `metric` | string | yes | requests, errors (5xx), latency (ms), bytes_out, bytes_in, cache_hits |
| `agg` | string | yes | sum for counts and bytes; avg, min, max, p75, p95, p99 for latency |
| `by` | string[] | yes | service, route, path, host, method, status, cache, country, as_name, ua, bot, referrer, router, ip |
| `filter` | [ConditionGroups](#schema-conditiongroups) | yes |  |
| `service_env` | string |  |  |
| `env` | string |  |  |
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |

<a id="schema-queryresult"></a>
### QueryResult

| Field | Type | Required | Notes |
|---|---|---|---|
| `metric` | string | yes |  |
| `agg` | string | yes |  |
| `by` | string[] | yes |  |
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `step` | integer | yes |  |
| `ts` | integer (int64)[] | yes |  |
| `rows` | object[] | yes |  |

<a id="schema-notebookcell"></a>
### NotebookCell

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `title` | string | yes |  |
| `query` | [QuerySpec](#schema-queryspec) | yes |  |

<a id="schema-notebook"></a>
### Notebook

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `created_by` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |
| `cells` | [NotebookCell](#schema-notebookcell)[] | yes |  |

<a id="schema-notebookinput"></a>
### NotebookInput

On create `name` is required and `cells` defaults to an empty list. On update only the fields present change.

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string |  |  |
| `cells` | [NotebookCell](#schema-notebookcell)[] |  |  |

<a id="schema-alertrule"></a>
### AlertRule

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `query` | [QuerySpec](#schema-queryspec) | yes |  |
| `window_min` | integer | yes |  |
| `op` | `gt` \| `lt` | yes |  |
| `threshold` | number (double) | yes |  |
| `enabled` | boolean | yes |  |
| `state` | `ok` \| `firing` \| `disabled` | yes |  |
| `value` | number (double) |  | The number over the window when last checked |
| `last_fired_at` | string (date-time) |  |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-alertinput"></a>
### AlertInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `query` | [QuerySpec](#schema-queryspec) | yes |  |
| `window_min` | integer | yes |  |
| `op` | `gt` \| `lt` | yes |  |
| `threshold` | number (double) | yes |  |

<a id="schema-span"></a>
### Span

| Field | Type | Required | Notes |
|---|---|---|---|
| `trace_id` | string | yes |  |
| `span_id` | string | yes |  |
| `parent_id` | string, nullable | yes |  |
| `name` | string | yes |  |
| `service` | string | yes |  |
| `kind` | `server` \| `client` \| `internal` \| `producer` \| `consumer` | yes |  |
| `status` | `ok` \| `error` | yes |  |
| `start` | integer (int64) | yes | Unix time, milliseconds |
| `duration_ms` | number (double) | yes |  |
| `attributes` | map of string | yes |  |

<a id="schema-tracerow"></a>
### TraceRow

| Field | Type | Required | Notes |
|---|---|---|---|
| `trace_id` | string | yes |  |
| `start` | integer (int64) | yes |  |
| `method` | string | yes |  |
| `route` | string | yes |  |
| `path` | string | yes |  |
| `status_code` | integer | yes |  |
| `duration_ms` | number (double) | yes |  |
| `span_count` | integer | yes |  |
| `error` | boolean | yes |  |

<a id="schema-tracefacets"></a>
### TraceFacets

Counts per value, for the filter panel

| Field | Type | Required | Notes |
|---|---|---|---|
| `status` | map of integer | yes |  |
| `kind` | map of integer | yes |  |
| `service` | map of integer | yes |  |
| `span` | map of integer | yes |  |
| `method` | map of integer | yes |  |
| `route` | map of integer | yes |  |
| `path` | map of integer | yes |  |

<a id="schema-tracelist"></a>
### TraceList

| Field | Type | Required | Notes |
|---|---|---|---|
| `list` | `spans` \| `traces` | yes |  |
| `total` | integer | yes |  |
| `items` | [Span](#schema-span) or [TraceRow](#schema-tracerow)[] | yes |  |
| `facets` | [TraceFacets](#schema-tracefacets) | yes |  |

<a id="schema-trace"></a>
### Trace

| Field | Type | Required | Notes |
|---|---|---|---|
| `trace_id` | string | yes |  |
| `spans` | [Span](#schema-span)[] | yes |  |

<a id="schema-tracingconfig"></a>
### TracingConfig

| Field | Type | Required | Notes |
|---|---|---|---|
| `endpoint` | string | yes | OTLP/HTTP endpoint |
| `protocol` | string | yes |  |
| `token` | string | yes | Bearer token for the exporter |

<a id="schema-ipentry"></a>
### IpEntry

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `ip` | string | yes | Address or CIDR |
| `host` | string | yes | * or a host pattern |
| `note` | string | yes |  |

<a id="schema-botsettings"></a>
### BotSettings

| Field | Type | Required | Notes |
|---|---|---|---|
| `protection` | `off` \| `log` \| `challenge` | yes |  |
| `ai` | `allow` \| `log` \| `deny` | yes |  |

<a id="schema-fwrule"></a>
### FwRule

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `description` | string | yes |  |
| `conditions` | [ConditionGroups](#schema-conditiongroups) | yes |  |
| `action` | [ActionValue](#schema-actionvalue) | yes |  |
| `enabled` | boolean | yes |  |

<a id="schema-fwconfig"></a>
### FwConfig

| Field | Type | Required | Notes |
|---|---|---|---|
| `rules` | [FwRule](#schema-fwrule)[] | yes |  |
| `ip_blocks` | [IpEntry](#schema-ipentry)[] | yes |  |
| `bypasses` | [IpEntry](#schema-ipentry)[] | yes |  |
| `bots` | [BotSettings](#schema-botsettings) | yes |  |
| `known_bad_bots` | `off` \| `log` \| `deny` | yes |  |

<a id="schema-fwchange"></a>
### FwChange

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `text` | string | yes |  |
| `at` | string (date-time) | yes |  |

<a id="schema-fwstate"></a>
### FwState

| Field | Type | Required | Notes |
|---|---|---|---|
| `live` | [FwConfig](#schema-fwconfig) | yes |  |
| `draft` | [FwConfig](#schema-fwconfig) | yes |  |
| `changes` | [FwChange](#schema-fwchange)[] | yes | What differs between draft and live, newest first |
| `attack` | object | yes |  |

<a id="schema-fwconfiginput"></a>
### FwConfigInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `config` | [FwConfig](#schema-fwconfig) | yes |  |

<a id="schema-attackmodeinput"></a>
### AttackModeInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean | yes |  |
| `hours` | integer |  | Duration; 0 or absent means until turned off |

<a id="schema-fwtraffic"></a>
### FwTraffic

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `step` | integer | yes |  |
| `series` | object[] | yes |  |
| `totals` | map of integer (int64) | yes | Keyed by decision: allowed, denied, challenged, logged, rate_limited |
| `group` | string | yes |  |
| `groups` | object[] | yes |  |

<a id="schema-fwbots"></a>
### FwBots

| Field | Type | Required | Notes |
|---|---|---|---|
| `total` | integer (int64) | yes |  |
| `bot_requests` | integer (int64) | yes |  |
| `series` | object[] | yes |  |
| `verified` | object[] | yes |  |
| `unknown` | object[] | yes |  |

<a id="schema-fwauditentry"></a>
### FwAuditEntry

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `at` | string (date-time) | yes |  |
| `actor` | string | yes |  |
| `kind` | `rule` \| `ip_block` \| `bypass` \| `bots` \| `attack_mode` \| `publish` | yes |  |
| `text` | string | yes |  |

<a id="schema-persistentaction"></a>
### PersistentAction

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `type` | `rate_limit` \| `rule` | yes |  |
| `action` | `deny` \| `challenge` | yes |  |
| `host` | string | yes |  |
| `ip` | string | yes |  |
| `start` | string (date-time) | yes |  |
| `end` | string (date-time) | yes |  |
| `requests` | integer (int64) | yes |  |

<a id="schema-redirect"></a>
### Redirect

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `source` | string | yes |  |
| `destination` | string | yes |  |
| `status` | `301` \| `302` \| `307` \| `308` | yes |  |
| `case_sensitive` | boolean | yes |  |

<a id="schema-redirectinput"></a>
### RedirectInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `source` | string | yes |  |
| `destination` | string | yes |  |
| `status` | `301` \| `302` \| `307` \| `308` |  |  |
| `case_sensitive` | boolean |  |  |

<a id="schema-routingrule"></a>
### RoutingRule

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `description` | string | yes |  |
| `enabled` | boolean | yes |  |
| `conditions` | [ConditionGroups](#schema-conditiongroups) | yes |  |
| `case_sensitive` | boolean | yes |  |
| `actions` | [ActionValue](#schema-actionvalue)[] | yes |  |

<a id="schema-routingruleinput"></a>
### RoutingRuleInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `description` | string |  |  |
| `enabled` | boolean |  |  |
| `conditions` | [ConditionGroups](#schema-conditiongroups) | yes |  |
| `case_sensitive` | boolean |  |  |
| `actions` | [ActionValue](#schema-actionvalue)[] | yes |  |

<a id="schema-routinghistoryentry"></a>
### RoutingHistoryEntry

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `at` | string (date-time) | yes |  |
| `actor` | string | yes |  |
| `text` | string | yes |  |

<a id="schema-purge"></a>
### Purge

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `at` | string (date-time) | yes |  |
| `actor` | string | yes |  |
| `kind` | `tag` \| `path` \| `all` | yes |  |
| `targets` | string[] | yes |  |
| `layer` | `edge` \| `origin` | yes |  |

<a id="schema-purgeinput"></a>
### PurgeInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `kind` | `tag` \| `path` \| `all` | yes |  |
| `tags` | string[] |  | For kind=tag |
| `paths` | string[] |  | For kind=path: path prefixes |
| `layer` | `edge` \| `origin` |  | Required for kind=all: the edge cache or the static origin |

<a id="schema-redirectimport"></a>
### RedirectImport

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [RedirectInput](#schema-redirectinput)[] | yes |  |

<a id="schema-routeorder"></a>
### RouteOrder

| Field | Type | Required | Notes |
|---|---|---|---|
| `ids` | string[] | yes | Every rule id, in the new order |

<a id="schema-alertpatch"></a>
### AlertPatch

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean | yes |  |

<a id="schema-cdnshare"></a>
### CdnShare

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `requests` | integer (int64) | yes |  |
| `share` | number (double) | yes | 0 to 1 |

<a id="schema-cdnsummary"></a>
### CdnSummary

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `routers` | [CdnShare](#schema-cdnshare)[] | yes |  |
| `hosts` | [CdnShare](#schema-cdnshare)[] | yes |  |
| `requests` | object | yes |  |
| `caching` | object | yes |  |
| `static` | object | yes |  |

<a id="schema-webstatsconfig"></a>
### WebStatsConfig

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean | yes |  |
| `since` | string (date-time), nullable | yes |  |

<a id="schema-webstatsconfiginput"></a>
### WebStatsConfigInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean | yes |  |

<a id="schema-kpitotals"></a>
### KpiTotals

| Field | Type | Required | Notes |
|---|---|---|---|
| `visitors` | integer (int64) | yes |  |
| `page_views` | integer (int64) | yes |  |
| `bounce_rate` | number (double) | yes | 0 to 1 |

<a id="schema-analytics"></a>
### Analytics

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `totals` | [KpiTotals](#schema-kpitotals) | yes |  |
| `previous` | [KpiTotals](#schema-kpitotals) | yes |  |
| `series` | object + [KpiTotals](#schema-kpitotals)[] | yes |  |
| `rows` | map of object[] | yes | Keyed by dimension: page, route, hostname, referrer, utm_source, utm_medium, utm_campaign, utm_term, utm_content, country, device, browser, os. A UTM dimension lists only visits that carried the parameter. |

<a id="schema-insightsmetric"></a>
### InsightsMetric

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | `res` \| `fcp` \| `lcp` \| `inp` \| `cls` \| `ttfb` | yes |  |
| `value` | number (double) | yes |  |
| `score` | number (double) | yes |  |
| `dist` | object | yes |  |

<a id="schema-insightsrow"></a>
### InsightsRow

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `value` | number (double) | yes |  |
| `score` | number (double) | yes |  |
| `samples` | integer (int64) | yes |  |

<a id="schema-insights"></a>
### Insights

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `device` | `desktop` \| `mobile` | yes |  |
| `metric` | `res` \| `fcp` \| `lcp` \| `inp` \| `cls` \| `ttfb` | yes |  |
| `pct` | `75` \| `90` \| `95` \| `99` | yes |  |
| `samples` | integer (int64) | yes |  |
| `metrics` | [InsightsMetric](#schema-insightsmetric)[] | yes |  |
| `series` | object[] | yes |  |
| `routes` | [InsightsRow](#schema-insightsrow)[] | yes |  |
| `paths` | [InsightsRow](#schema-insightsrow)[] | yes |  |
| `countries` | [InsightsRow](#schema-insightsrow)[] | yes |  |

<a id="schema-blobregion"></a>
### BlobRegion

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `label` | string | yes |  |

<a id="schema-bloblimits"></a>
### BlobLimits

| Field | Type | Required | Notes |
|---|---|---|---|
| `storage_bytes` | integer (int64) | yes |  |
| `simple_ops` | integer (int64) | yes |  |
| `advanced_ops` | integer (int64) | yes |  |
| `transfer_bytes` | integer (int64) | yes |  |

<a id="schema-blobconnection"></a>
### BlobConnection

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `project_id` | string | yes |  |
| `project_name` | string | yes |  |
| `prefix` | string | yes |  |
| `environments` | string[] | yes | The environments of the project whose services received the variables |
| `token_kind` | `read_write` \| `read_only` | yes | Which token the connection wrote; null when it wrote none |
| `s3` | boolean | yes | Whether the S3 variables were written too |
| `vars` | string[] | yes | Names of the variables written to the project's services |

<a id="schema-blobstore"></a>
### BlobStore

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `region` | string | yes |  |
| `s3_endpoint` | string | yes | The S3-compatible endpoint; the bucket is the store's id |
| `access` | `private` \| `public` | yes |  |
| `created_at` | string (date-time) | yes |  |
| `token_rotated_at` | string (date-time), nullable | yes |  |
| `size` | integer (int64) | yes |  |
| `objects` | integer (int64) | yes |  |
| `simple_ops` | integer (int64) | yes |  |
| `advanced_ops` | integer (int64) | yes |  |
| `transfer_bytes` | integer (int64) | yes |  |
| `limits` | [BlobLimits](#schema-bloblimits) | yes |  |
| `connections` | [BlobConnection](#schema-blobconnection)[] | yes |  |

<a id="schema-blobstoreinput"></a>
### BlobStoreInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `region` | string | yes |  |
| `access` | `private` \| `public` | yes |  |
| `connect` | [BlobConnectionInput](#schema-blobconnectioninput) |  |  |

<a id="schema-blobstoredelete"></a>
### BlobStoreDelete

| Field | Type | Required | Notes |
|---|---|---|---|
| `confirm` | string[] | yes | The store's name, then the phrase "delete my blob" |

<a id="schema-blobrotateinput"></a>
### BlobRotateInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `delay_days` | integer |  |  |

<a id="schema-blobrotateresult"></a>
### BlobRotateResult

| Field | Type | Required | Notes |
|---|---|---|---|
| `rotated_at` | string (date-time) | yes |  |
| `old_token_valid_until` | string (date-time), nullable | yes |  |

<a id="schema-blobconnectioninput"></a>
### BlobConnectionInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string | yes |  |
| `prefix` | string | yes |  |
| `token` | boolean |  | Write a token variable (default true) |
| `token_kind` | `read_write` \| `read_only` |  | Default read_write |
| `s3` | boolean |  | Also write the S3 variables (default false; needs the admin role) |
| `environments` | string[] |  | Names of the project's environments to write to; all of them when omitted. Must not be empty when given. |

<a id="schema-blobstorepatch"></a>
### BlobStorePatch

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string |  |  |
| `access` | `private` \| `public` |  |  |

<a id="schema-blobaccesskey"></a>
### BlobAccessKey

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `access_key_id` | string | yes | Public, 20 characters, starts with TKIA |
| `secret_hint` | string | yes | The last 4 characters of the secret access key |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time), nullable | yes |  |
| `status` | `active` \| `revoked` | yes |  |
| `connection_id` | string, nullable | yes | The connection that created it, if any |
| `project_name` | string, nullable | yes |  |

<a id="schema-blobaccesskeyinput"></a>
### BlobAccessKeyInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |

<a id="schema-blobaccesskeycreated"></a>
### BlobAccessKeyCreated

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | [BlobAccessKey](#schema-blobaccesskey) | yes |  |
| `secret_access_key` | string | yes | 40 characters. Shown once. |

<a id="schema-blobtoken"></a>
### BlobToken

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `kind` | `read_write` \| `read_only` | yes |  |
| `hint` | string | yes | The last 4 characters of the token |
| `created_at` | string (date-time) | yes |  |
| `expires_at` | string (date-time), nullable | yes |  |
| `last_used_at` | string (date-time), nullable | yes |  |
| `status` | `active` \| `revoked` | yes |  |
| `connection_id` | string, nullable | yes |  |
| `project_name` | string, nullable | yes |  |

<a id="schema-blobtokeninput"></a>
### BlobTokenInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `kind` | `read_write` \| `read_only` | yes |  |
| `name` | string |  |  |
| `expires_in_days` | integer, nullable |  | Omit or null for a token that does not expire |

<a id="schema-blobtokencreated"></a>
### BlobTokenCreated

| Field | Type | Required | Notes |
|---|---|---|---|
| `token` | [BlobToken](#schema-blobtoken) | yes |  |
| `value` | string | yes | The whole token, `trf_blob_rw_...` or `trf_blob_ro_...`. Shown once. |

<a id="schema-blobcredentials"></a>
### BlobCredentials

| Field | Type | Required | Notes |
|---|---|---|---|
| `access_keys` | [BlobAccessKey](#schema-blobaccesskey)[] | yes |  |
| `tokens` | [BlobToken](#schema-blobtoken)[] | yes |  |

<a id="schema-blobenvlocalinput"></a>
### BlobEnvLocalInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `prefix` | string | yes |  |
| `token_kind` | `read_write` \| `read_only` | yes |  |
| `s3` | boolean |  | Include S3 credentials (admin only) |

<a id="schema-blobenvlocal"></a>
### BlobEnvLocal

| Field | Type | Required | Notes |
|---|---|---|---|
| `vars` | object[] | yes |  |
| `content` | string | yes | The same variables as a ready-to-paste .env file |

<a id="schema-confirminput"></a>
### ConfirmInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `confirm` | string | yes | What must be typed to confirm: a slug, a username or a name, as the operation says |

<a id="schema-meinput"></a>
### MeInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `default_org` | string, nullable |  | Slug of the team to open first |

<a id="schema-personaltoken"></a>
### PersonalToken

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `scope` | string | yes | full, or one team's slug |
| `hint` | string | yes | The last 4 characters of the token |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time), nullable | yes |  |
| `expires_at` | string (date-time), nullable | yes |  |

<a id="schema-personaltokenlist"></a>
### PersonalTokenList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [PersonalToken](#schema-personaltoken)[] | yes |  |

<a id="schema-personaltokeninput"></a>
### PersonalTokenInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes |  |
| `scope` | string |  | full (the default) or a team slug |
| `expires_in_days` | integer, nullable |  | Omit or null for a token that does not expire |

<a id="schema-personaltokencreated"></a>
### PersonalTokenCreated

| Field | Type | Required | Notes |
|---|---|---|---|
| `token` | [PersonalToken](#schema-personaltoken) | yes |  |
| `value` | string | yes | trf_pat_ followed by 32 characters. Shown once. |

<a id="schema-invite"></a>
### Invite

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `org` | object | yes |  |
| `role` | `viewer` \| `developer` \| `admin` \| `owner` | yes |  |
| `invited_by` | string | yes | Display name of the person who invited you |
| `created_at` | string (date-time) | yes |  |

<a id="schema-invitelist"></a>
### InviteList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Invite](#schema-invite)[] | yes |  |

<a id="schema-identity"></a>
### Identity

| Field | Type | Required | Notes |
|---|---|---|---|
| `provider` | `github` \| `google` \| `email` | yes |  |
| `label` | string | yes | The login or address at that provider |
| `linked_at` | string (date-time) | yes |  |

<a id="schema-identitylist"></a>
### IdentityList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Identity](#schema-identity)[] | yes |  |
| `available` | `github` \| `google` \| `email`[] | yes | Providers that are not linked yet |

<a id="schema-identitylink"></a>
### IdentityLink

| Field | Type | Required | Notes |
|---|---|---|---|
| `url` | string, nullable | yes |  |

<a id="schema-notificationchannels"></a>
### NotificationChannels

| Field | Type | Required | Notes |
|---|---|---|---|
| `in_app` | boolean | yes |  |
| `email` | boolean | yes |  |

<a id="schema-notificationprefs"></a>
### NotificationPrefs

| Field | Type | Required | Notes |
|---|---|---|---|
| `prefs` | object | yes |  |

<a id="schema-paymentmethod"></a>
### PaymentMethod

| Field | Type | Required | Notes |
|---|---|---|---|
| `brand` | string | yes |  |
| `last4` | string | yes |  |
| `exp_month` | integer | yes |  |
| `exp_year` | integer | yes |  |

<a id="schema-catalogplan"></a>
### CatalogPlan

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | string | yes | The plan id |
| `name` | string | yes |  |
| `price_cents` | integer | yes | Per team per month |
| `annual_price_cents` | integer | yes | Per team per month when paid yearly |

<a id="schema-billing"></a>
### Billing

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | string | yes |  |
| `plan_name` | string | yes |  |
| `price_cents` | integer | yes |  |
| `interval` | `month` \| `year` | yes |  |
| `renews_at` | string (date-time), nullable | yes |  |
| `billing_email` | string | yes |  |
| `payment_method` | [PaymentMethod](#schema-paymentmethod) |  |  |
| `catalog` | [CatalogPlan](#schema-catalogplan)[] | yes |  |

<a id="schema-billingpatch"></a>
### BillingPatch

| Field | Type | Required | Notes |
|---|---|---|---|
| `billing_email` | string (email) | yes |  |

<a id="schema-checkoutinput"></a>
### CheckoutInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `plan` | string | yes | A paid plan id |
| `interval` | `month` \| `year` | yes |  |

<a id="schema-urlresult"></a>
### UrlResult

| Field | Type | Required | Notes |
|---|---|---|---|
| `url` | string | yes |  |

<a id="schema-spendsettings"></a>
### SpendSettings

| Field | Type | Required | Notes |
|---|---|---|---|
| `limit_cents` | integer, nullable | yes | Monthly cap on usage beyond the plan; null for no limit |
| `alerts` | `50` \| `75` \| `100`[] | yes | Percentages of the limit that send a notification |
| `pause_at_limit` | boolean | yes | Pause projects when the limit is reached |
| `spent_cents` | integer | yes | Usage beyond the plan so far this month |

<a id="schema-spendinput"></a>
### SpendInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `limit_cents` | integer, nullable | yes |  |
| `alerts` | `50` \| `75` \| `100`[] | yes |  |
| `pause_at_limit` | boolean | yes |  |

<a id="schema-invoice"></a>
### Invoice

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `number` | string | yes |  |
| `date` | string (date-time) | yes |  |
| `amount_cents` | integer | yes |  |
| `status` | `paid` \| `open` \| `void` | yes |  |
| `pdf_url` | string | yes |  |

<a id="schema-invoicelist"></a>
### InvoiceList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Invoice](#schema-invoice)[] | yes |  |

<a id="schema-webhookeventkind"></a>
### WebhookEventKind

Type: `deploy.started` \| `deploy.succeeded` \| `deploy.failed` \| `instance.restarted` \| `service.sleeping` \| `service.woke` \| `alert.fired` \| `alert.resolved` \| `usage.threshold` \| `member.added` \| `member.removed`

<a id="schema-webhookdelivery"></a>
### WebhookDelivery

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `event` | string | yes | A WebhookEventKind, or ping |
| `status` | integer, nullable | yes | The HTTP status the endpoint answered; null when it did not answer |
| `ms` | integer | yes |  |
| `at` | string (date-time) | yes |  |
| `ok` | boolean | yes |  |

<a id="schema-webhookdeliverylist"></a>
### WebhookDeliveryList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [WebhookDelivery](#schema-webhookdelivery)[] | yes |  |

<a id="schema-webhook"></a>
### Webhook

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `url` | string | yes |  |
| `events` | [WebhookEventKind](#schema-webhookeventkind)[] | yes |  |
| `enabled` | boolean | yes |  |
| `created_at` | string (date-time) | yes |  |
| `secret_hint` | string | yes | The last 4 characters of the signing secret |
| `last_delivery` | [WebhookDelivery](#schema-webhookdelivery) |  |  |

<a id="schema-webhooklist"></a>
### WebhookList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Webhook](#schema-webhook)[] | yes |  |

<a id="schema-webhookinput"></a>
### WebhookInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `url` | string (uri) | yes |  |
| `events` | [WebhookEventKind](#schema-webhookeventkind)[] | yes |  |

<a id="schema-webhookpatch"></a>
### WebhookPatch

| Field | Type | Required | Notes |
|---|---|---|---|
| `enabled` | boolean |  |  |
| `events` | [WebhookEventKind](#schema-webhookeventkind)[] |  |  |

<a id="schema-webhookcreated"></a>
### WebhookCreated

| Field | Type | Required | Notes |
|---|---|---|---|
| `webhook` | [Webhook](#schema-webhook) | yes |  |
| `secret` | string | yes | whsec_ followed by 32 characters. Shown once. |

<a id="schema-protection"></a>
### Protection

| Field | Type | Required | Notes |
|---|---|---|---|
| `mode` | `off` \| `members` \| `password` | yes |  |
| `password_set` | boolean | yes |  |
| `shareable_links` | boolean | yes | Members may create links that let one person in without signing in |

<a id="schema-protectioninput"></a>
### ProtectionInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `mode` | `off` \| `members` \| `password` | yes |  |
| `password` | string |  |  |
| `shareable_links` | boolean | yes |  |

<a id="schema-projectprotection"></a>
### ProjectProtection

| Field | Type | Required | Notes |
|---|---|---|---|
| `mode` | `inherit` \| `off` \| `members` \| `password` | yes |  |
| `password_set` | boolean | yes |  |
| `bypass_set` | boolean |  | Whether automation has a bypass secret |
| `trusted_ips` | string[] |  |  |

<a id="schema-projectprotectioninput"></a>
### ProjectProtectionInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `mode` | `inherit` \| `off` \| `members` \| `password` | yes |  |
| `password` | string |  |  |
| `trusted_ips` | string[] |  | Addresses or CIDR ranges let through without asking; left out keeps them |

<a id="schema-protectionlinkinput"></a>
### ProtectionLinkInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `host` | string | yes |  |
| `hours` | integer |  |  |

<a id="schema-protectionlink"></a>
### ProtectionLink

| Field | Type | Required | Notes |
|---|---|---|---|
| `url` | string | yes |  |
| `expires_at` | string (date-time) | yes |  |

<a id="schema-blobobject"></a>
### BlobObject

| Field | Type | Required | Notes |
|---|---|---|---|
| `pathname` | string | yes |  |
| `size` | integer (int64) | yes |  |
| `content_type` | string | yes |  |
| `uploaded_at` | string (date-time) | yes |  |
| `url` | string | yes |  |

<a id="schema-bloblisting"></a>
### BlobListing

| Field | Type | Required | Notes |
|---|---|---|---|
| `prefix` | string | yes |  |
| `folders` | string[] | yes | One level down, each ending in / |
| `items` | [BlobObject](#schema-blobobject)[] | yes |  |

<a id="schema-blobputinput"></a>
### BlobPutInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `pathname` | string | yes |  |
| `size` | integer (int64) | yes |  |
| `content_type` | string |  |  |

<a id="schema-blobusage"></a>
### BlobUsage

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `series` | object[] | yes |  |
| `stores` | object[] | yes |  |

<a id="schema-sandbox"></a>
### Sandbox

| Field | Type | Required | Notes |
|---|---|---|---|
| `env` | [SandboxEnvVar](#schema-sandboxenvvar)[] | yes | Variables set in every shell. A secret's value is never returned. |
| `id` | string | yes |  |
| `name` | string | yes |  |
| `runtime` | string | yes | node22, python312 or ubuntu |
| `vcpu` | integer | yes | 1, 2, 4 or 8 |
| `memory_gb` | integer | yes | 1, 2, 4, 8 or 16; at least 1 per vCPU |
| `timeout_min` | integer | yes | 5, 15, 30, 60, 180 or 300 when created; grows by what `extendSandbox` adds, up to the plan's `sandbox_max_min` |
| `status` | `running` \| `stopped` | yes |  |
| `stopped_reason` | `requested` \| `timeout` | yes |  |
| `created_at` | string (date-time) | yes |  |
| `created_by` | string | yes |  |
| `expires_at` | string (date-time) | yes |  |
| `stopped_at` | string (date-time), nullable | yes |  |
| `repo_url` | string, nullable | yes |  |
| `ref` | string, nullable | yes |  |
| `snapshot_id` | string, nullable | yes |  |
| `ports` | object[] | yes |  |

<a id="schema-sandboxinput"></a>
### SandboxInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string |  |  |
| `runtime` | string |  |  |
| `vcpu` | integer |  |  |
| `memory_gb` | integer |  |  |
| `timeout_min` | integer |  |  |
| `repo_url` | string |  |  |
| `ref` | string |  |  |
| `ports` | integer[] |  |  |
| `snapshot_id` | string |  |  |
| `env` | [SandboxEnvInput](#schema-sandboxenvinput)[] |  |  |

<a id="schema-sandboxenvvar"></a>
### SandboxEnvVar

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes |  |
| `value` | string |  | Omitted when `secret` is true |
| `secret` | boolean | yes |  |

<a id="schema-sandboxenvinput"></a>
### SandboxEnvInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `key` | string | yes | Not TRANSFORM_-prefixed; each key once |
| `value` | string |  | Leave out for a secret that already exists to keep its value |
| `secret` | boolean |  |  |

<a id="schema-sandboxenvput"></a>
### SandboxEnvPut

| Field | Type | Required | Notes |
|---|---|---|---|
| `env` | [SandboxEnvInput](#schema-sandboxenvinput)[] | yes |  |

<a id="schema-sandboxextendinput"></a>
### SandboxExtendInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `minutes` | `15` \| `30` \| `60` | yes | Added to the time left |

<a id="schema-sandboxlist"></a>
### SandboxList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [Sandbox](#schema-sandbox)[] | yes |  |
| `limit` | integer | yes | Running at once, from the plan |
| `running` | integer | yes |  |

<a id="schema-snapshot"></a>
### Snapshot

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | string | yes |  |
| `name` | string | yes |  |
| `sandbox_id` | string | yes |  |
| `sandbox_name` | string | yes |  |
| `size_bytes` | integer (int64) | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-snapshotinput"></a>
### SnapshotInput

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string |  |  |

<a id="schema-sandboxlogline"></a>
### SandboxLogLine

| Field | Type | Required | Notes |
|---|---|---|---|
| `t` | string (date-time) | yes |  |
| `stream` | `stdout` \| `stderr` | yes |  |
| `text` | string | yes |  |

<a id="schema-sandboxusage"></a>
### SandboxUsage

| Field | Type | Required | Notes |
|---|---|---|---|
| `from` | integer (int64) | yes | Unix time, seconds |
| `to` | integer (int64) | yes | Unix time, seconds |
| `series` | object[] | yes |  |
| `sandboxes` | object[] | yes |  |

<a id="schema-driverow"></a>
### DriveRow

| Field | Type | Required | Notes |
|---|---|---|---|
| `attached` | boolean | yes | Whether the service is configured to have a disk. |
| `origin` | `transform.yaml` \| `override` |  | Where the disk is configured. |
| `mount_path` | string, nullable |  |  |
| `size_bytes` | integer (int64), nullable |  | What the disk may hold. |
| `used_bytes` | integer (int64), nullable |  | What it holds, as last measured by its host. |
| `used_at` | string (date-time), nullable |  |  |
| `host` | string, nullable |  | The host the data lives on. A service with a disk cannot move to another. |
| `status` | `active` \| `removing` \| `removed` |  | The data's state; absent when there never was a disk. |
| `delete_after` | string (date-time), nullable |  | When the data is deleted; set while the disk is detached. |
| `warning` | `nearly_full` \| `full` |  |  |
| `driver` | string | yes | How the host stores it: local (a Docker volume). |
| `limit` | `soft` \| `hard` | yes | soft: the size is measured and warned about, not enforced by the host. |
| `service_env_id` | string | yes |  |
| `project_id` | string | yes |  |
| `project_name` | string | yes |  |
| `service_name` | string | yes |  |
| `environment_name` | string | yes |  |

<a id="schema-drivelist"></a>
### DriveList

| Field | Type | Required | Notes |
|---|---|---|---|
| `items` | [DriveRow](#schema-driverow)[] | yes |  |
| `provisioned_bytes` | integer (int64) | yes |  |
| `used_bytes` | integer (int64) | yes |  |
| `limit_gb` | integer | yes | The plan's cap for one disk |

<a id="schema-daemon"></a>
### Daemon

| Field | Type | Required | Notes |
|---|---|---|---|
| `service_env_id` | string | yes |  |
| `service_name` | string | yes |  |
| `environment_name` | string | yes |  |
| `state` | `running` \| `degraded` \| `stopped` \| `building` | yes |  |
| `instances_running` | integer | yes |  |
| `instances_desired` | integer | yes |  |
| `instance_type` | string, nullable | yes |  |
| `running_since` | string (date-time), nullable | yes |  |
| `last_deploy_at` | string (date-time), nullable | yes |  |
| `last_deploy_sha` | string, nullable | yes |  |
| `restarts` | integer | yes |  |

