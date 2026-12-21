# Control plane: full implementation plan (Go)

## Context
The host agent (`transform-deploy/host-agent`, Rust, done in Phases 0–7) dials out to a control plane over `ControlPlane.Session` in `proto/deployer.proto`, but no control plane exists. This plan builds it: a **multi-tenant PaaS**. Users sign in, connect a GitHub repo (often a monorepo), and every push to a deploy branch builds and deploys **only the services whose watched folders changed**. Skipping services that didn't change saves the platform's build and deploy resources.

Decisions made with the user:
- **Flow:** GitHub push webhook → the control plane resolves which services changed, using each service's watched folders → it enqueues build jobs carrying a fully resolved spec → **workers** build the images → the control plane tells **host agents** to deploy.
- **Tenancy:** multi-tenant with **untrusted** user code. Every row is org-scoped, and builds are isolated and resource-limited.
- **Language:** Go. **Queue:** Postgres with River.
- **Auth:** **transform-identity** (the existing OIDC provider at `~/transform-identity`) is the account system. **GitHub** is both a linked login and the repo connector.
- **Spec:** `transform.yaml` in the repo, read at the pushed commit. Secrets and env values live in the dashboard.
- **Interfaces:** REST API, `transform` CLI and web dashboard.

Decided by me, to be stated in the plan:
- Dashboard stack: React, Vite and TypeScript, embedded in the binary.
- Registry: self-hosted `distribution` with control-plane token auth.
- Routing: a Go edge router role in the same binary.
- Tests live under `control-plane/tests/`, following the existing project rule.

## Core idea: content keys, not commit diffs
"Did a watched folder change?" is answered by **comparing content, not walking commits**. That makes force-pushes, reverts, rebases, failed deploys and queued pushes all correct with no special cases.

- **`content_key`** = sha256 over:
  - the service's *build* spec (type, build section) in canonical JSON;
  - then, for every file tracked at the pushed commit that the service's watch set matches, sorted by path: `path \0 mode \0 blob_oid`.

  The blob ids come from `git ls-tree -r` on a **blobless bare mirror** (`--filter=blob:none`), so no file contents are downloaded. Gitlinks (submodules) count by their commit id.
- **`release_key`** = sha256(image digest, *runtime* spec (port, health, resources, hosts), env/secret version).
- Decision per service on each push:
  1. If the `release_key` equals the deployed release → **skip** ("no watched changes").
  2. Else, if a successful build exists with the same `content_key` → **deploy without building**. This covers reverts, re-pushes, and runtime-only config or env changes.
  3. Else → **build and deploy**.
- The `last_deployed_sha` advances **only on success**, so a failed deploy is retried by the next push automatically.
- **Explanations:** `git diff --name-only --no-renames <last_deployed_sha> <head>` filtered by the same matcher gives "deployed because `packages/shared/x.ts` matched `packages/shared/**`". This is for display only, capped at 100 files. If the old sha is gone (force push or gc), it says so; the key still decides.

### `transform.yaml` (version 1)
```yaml
version: 1
services:
  api:
    type: container                    # container | static
    watch:                             # gitignore-style, doublestar; "!" excludes; last match wins
      - services/api/**
      - packages/shared/**
      - "!**/*.md"
    build: { context: ., dockerfile: services/api/Dockerfile, target: prod, args: { NODE_ENV: production } }
    run:
      port: 8000                       # container port; the control plane allocates the host port
      health: { http: /healthz, timeout: 60s }
      resources: { cpu: 0.5, memory: 512Mi }
      secrets: [DATABASE_URL]          # names only; values are set in the dashboard
  web:
    type: static
    watch: [apps/web/**, packages/ui/**]
    build: { image: node:22, command: "pnpm i --frozen-lockfile && pnpm --filter web build", output: apps/web/dist }
```
Rules:
- The Dockerfile and `.dockerignore` are **always** inputs.
- If `watch` is omitted, it defaults to `<context>/**`, and `config validate` warns when that is the repo root.
- Editing `transform.yaml` only affects the services whose own sections changed (comments don't count).
- A service removed from the file is marked **orphaned**. It is never auto-deleted; the dashboard offers a delete action.
- A missing or invalid file makes a failed GitHub check run with line-numbered errors, and nothing deploys.
- Ignored: tags, deleted branches, and branches not mapped to an environment.
- `[skip deploy]` in the head commit message skips the push. `deploy --force` bypasses the keys.
- Publish a JSON Schema for editor autocompletion.

## Architecture
```
GitHub ──webhook──► transform-cp api ──River jobs (Postgres)──► transform-cp worker ──BuildKit──► registry
   ▲ check runs,        │   ▲ REST/SSE                                   │ logs → S3
   │ deployments        │   │                                            ▼
   └────────────────────┤   dashboard (embedded) / transform CLI     build done → Deploy job
                        │
          gRPC mTLS ◄───┴── host agents (Rust, dial out)     transform-cp edge ◄── users' HTTPS traffic
```
One binary `transform-cp` with roles `api` (REST, webhooks, agent gateway, scheduler), `worker` (builds; runs on separate builder machines) and `edge` (router), plus `migrate`. A separate binary, `transform`, is the CLI.

Layout (`transform-deploy/control-plane/`, module `transform-deploy/control-plane`):

| Path | Responsibility |
|---|---|
| `cmd/transform-cp` | entry point (the `transform` command is its own module, `../cli`) |
| `../core/spec` | parse and validate `transform.yaml`, canonical JSON, JSON Schema |
| `../core/glob` | the watch-pattern language: compile, validate, match (doublestar, `!` negation, last match wins) |
| `../core/watch` | selects a service's inputs, `content_key`, `release_key`, `Decide`, `Explain`, `Lint` against a tree |
| `../core/gitmirror` | blobless bare mirror cache: fetch with installation token (via `http.extraHeader` env, never argv), `ls-tree`, `diff`, `show`. Uses the `git` binary with `GIT_CONFIG_NOSYSTEM=1`, `protocol.file.allow=never` and no hooks. |
| `../cli` | the `transform` command (own module): `config validate`, `config schema`, `why`, and from Phase 9 the commands that talk to the API |
| `internal/config` | `CP_*` environment settings, validated together; production refuses insecure settings |
| `internal/server` | wires the api role: routes, listeners, shutdown, background pruning |
| `internal/store` | pgx v5 + sqlc queries; goose migrations in `migrations/` |
| `internal/api` | OpenAPI 3.1 spec-first (`api/openapi.yaml`, oapi-codegen strict server); RFC 9457 errors; cursor pagination; SSE `/api/v1/events` |
| `internal/auth` | identity OIDC (go-oidc), JWKS bearer verification, API-key introspection (cached 60s), sessions + CSRF, GitHub user OAuth linking, RBAC |
| `internal/gitprovider` | `Provider` interface plus GitHub App (go-github + ghinstallation): webhook verification, installations, tokens, check runs, deployment statuses |
| `internal/jobs` | River setup; `ResolvePush`, `Build`, `Deploy`, `Reconcile`, `Cleanup` |
| `internal/agentgw` | grpc-go `ControlPlane.Session` server, host CA and enrollment, sessions, command outbox, peer routing between replicas |
| `internal/build` | `Builder` interface; BuildKit implementation (moby/buildkit client); static builds; registry token server |
| `internal/deploy` | placement, port allocation, command assembly, deployment state machine, rollback |
| `internal/secrets` | envelope encryption (per-org DEK, AES-256-GCM, KEK from file/env; KMS later) |
| `internal/edge` | reverse proxy, certmagic TLS, routes via LISTEN/NOTIFY, static sites from S3 |
| `../web` | React + Vite + TS SPA (its own top-level folder, like `../cli` and `../core`) (TanStack Query, client generated by openapi-typescript), `go:embed` |
| `gen/` | `buf generate` from `../proto/deployer.proto` (shared with the agent) |
| `tests/` | all tests (project rule): `tests/unit/<pkg>/`, `tests/integration/`, `tests/e2e/`, `tests/support/` (fake OIDC, fake GitHub, git fixture builder, testcontainers Postgres) |

## Data model (Postgres; everything org-scoped)
- **Accounts:** `users(identity_sub, email, github_user_id)`, `orgs`, `members(role: owner|admin|developer|viewer)`, `platform_admins`, `sessions`, `audit_log`.
- **Git:** `git_installations(org, provider, installation_id, account)`, `projects(org, repo_id, full_name, installation, config_path)`, `environments(project, name, branch)`.
- **Services:** `services(project, name, type, status: active|orphaned)` and `service_envs(service, env, deployed_release_key, deployed_content_key, last_deployed_sha, current_build, current_deployment)`.
- **Pipeline:**
  - `pushes(delivery_id UNIQUE, project, ref, before, after, seq)`;
  - `decisions(push, service, outcome: build|redeploy|skip|error, reason, matched_files jsonb)`;
  - `builds(service, content_key, sha, status, image_digest | artifact_sha256, log_key)`, which is the cache;
  - `deployments(service_env, build, release_key, trigger: push|manual|rollback|env_change, status)`;
  - `deployment_targets(deployment, host, request_id, status)`, `deployment_events`.
- **Hosts:** `hosts(agent_id, name, labels, cpus, mem_total, private_ip, cert_fingerprint, status, last_seen)`, `agent_sessions(host, replica_addr)`, `agent_commands(host, request_id, payload, status)` as the outbox, `port_allocations(host, port, service_env)`, `host_metrics` (24 h raw, then downsampled).
- **Config:** `env_vars(service_env, key, value_enc, is_secret, version)` and `domains(service_env, hostname, verified_at)`.
- **Supersede rule:** a newer `push.seq` for the same `service_env` cancels pending builds and deploys. A running build finishes and feeds the cache, but does not deploy.

## Auth flows
- **Login** (both end in a control-plane session cookie: opaque, HttpOnly, SameSite=Lax, plus a CSRF token):
  - **(a) transform-identity:** OIDC authorization code + PKCE. The control plane is registered as a client via identity's `/oauth/register`.
  - **(b) Sign in with GitHub:** GitHub App user OAuth.
    - If the GitHub id is linked to a user, log in.
    - If not, send the user through identity login or registration, carrying the pending link in `state`, then link.
    - Every account is an identity account. transform-identity needs **no changes**.
- **Connect a repo:** this requires a linked GitHub account. The user installs the App; GitHub calls back with `installation_id`. The control plane **verifies via the user's token (`GET /user/installations`) that the user can access that installation** before binding it to the org, which stops installation hijacking. Then the user picks repos and environments (`production` = default branch).
- **API:** bearer identity access token (JWKS, `aud` checked), identity API key (introspection), or session. RBAC is checked per org on every handler. Host management needs `platform_admins`.
- **Webhooks:** HMAC `X-Hub-Signature-256` with a constant-time compare, dedupe on `X-GitHub-Delivery`, then store and enqueue `ResolvePush` **in one transaction**, and return 202 in under 100 ms.

## Agent side changes (Rust, `host-agent/`, Phase 7 below)
The proto only gets **new fields**, so old agents keep working:
- `DeployContainer.resources {nano_cpus, memory_bytes, pids_limit}`, `PortMapping.host_ip`, `network`, `labels`.
- `Hello.host {cpus, mem_total, private_ip, labels}`.
- The agent always sets `no-new-privileges` and drops `NET_RAW`, `MKNOD`, `SYS_CHROOT`, `AUDIT_WRITE` and `SETFCAP`. It creates one Docker network per org (`transform-org-<id>`), and host ports bind only to the private IP, which the edge reaches.
- Agent app name = `s-<12 hex of service_env id>`, which passes the agent's `validate_app`.

## Phases
Each phase ends with `go vet`, `golangci-lint run`, `go test ./tests/...` green, and a commit. Each phase touches mostly its own packages. Phases 4, 5 and 7 can run in parallel after Phase 3.

**0. Toolchain + skeleton.**
- Install Go 1.26 in user space (`~/.local/go`), plus buf, sqlc, goose, golangci-lint and oapi-codegen as `go tool` deps.
- Module, layout, `Makefile` (`gen`, `test`, `lint`, `dev`).
- `deploy/compose.dev.yaml`: Postgres 16, `registry:3`, `moby/buildkit:rootless`, adobe/s3mock.
- `tests/support` testcontainers Postgres.
- Copy this plan to `control-plane/PLAN.md`.

**Phase 0 status: DONE.** Deviations and findings:
- Installed Go **1.27.5** (the latest stable; 1.26 was the plan's guess), checksum-verified, in `~/.local/go`.
- Postgres in tests and compose is `postgres:16.10-alpine`, already on this host. The dev stack uses ports 15432, 15000, 19090 and 11234, because 5432 and 8080 are taken by other stacks here.
- `buf generate ../proto --template buf.gen.yaml` uses managed mode to supply `go_package`, so the shared proto stays untouched. Generated code in `gen/deployer/v1` is committed.
- testcontainers' reaper (Ryuk) is disabled so tests only create `cp-it-*` containers; cleanup is `t.Cleanup` plus `make clean-it`. Postgres must be awaited by its **second** "ready to accept connections" log line, since a port-open check connects during init and gets reset. Published on loopback only.
- `make lint` also fails if a `_test.go` appears outside `tests/` (project rule).
- Not done in Phase 0 because it is not needed yet: sqlc, goose and oapi-codegen are pinned but have no config or output (Phase 2).

**1. Watch engine (the heart).**
- `spec`, `watch` and `gitmirror`, with content keys, release keys, decisions and explanations.
- CLI subcommands `transform config validate` and `transform why <service> [--base <sha>]`, which run the same code locally on a checkout.
- Tests: a git fixture builder makes real temp repos (monorepo with api, worker, web and `packages/shared`). It covers the matcher's table tests (negation order, `**`, dotfiles, renames counting both paths, submodules) and key stability (comment-only YAML edit = same key; revert = same key; force push = correct).

**Phase 1 status: DONE.** What was built, and what a later phase must know:
- **Pattern language** (`internal/glob`, documented in its package comment): root-relative; `*` stays inside a directory, `**` crosses them; a pattern with no `/` matches at any depth (like gitignore); a pattern that matches a directory covers everything beneath it; a trailing `/` means directories only; `!` excludes and **the last matching pattern wins**; `{a,b}` and `[a-c]` work; backslash escapes and `..` are rejected. Dotfiles are ordinary files.
- **Spec** (`internal/spec`): strict (unknown keys, wrong types, duplicate keys, aliases, anchors, merge keys and custom tags are errors) with line and column on every issue. Limits: 256 KiB, 50 services, 100 watch patterns. Static services have no `context` (the build runs at the repo root; `output` is root-relative). `run.hosts` and placement labels are deliberately absent until Phase 6. JSON Schema is embedded (`spec.SchemaJSON`) and a test keeps its keys equal to the Go types.
- **Keys** (`internal/watch`): `ContentKey` = sha256 of the canonical build spec + sorted `path NUL mode NUL oid NUL` for every input. Inputs are the files the watch list selects plus the Dockerfile, its `.dockerignore` and the context `.dockerignore`, which count even when the watch list excludes them. `ReleaseKey` = sha256(artifact, canonical runtime spec, env version). Canonical forms are golden-tested; changing them must bump `canonVersion`. Mutation checks confirmed the tests catch a key that ignores mode, spec, implicit inputs, ordering, or field separators.
- **Decide**: skip / redeploy-from-cache / build, per the plan. Call it again after a build with `Cached` set: if the new artifact equals what is deployed, it returns skip, so an input change that does not alter the image never replaces a container.
- **Explain** is display only. A property test holds it to the keys across 408 commit pairs of a scripted history (equal keys exactly when the diff touches no input).
- **Git access** (`internal/gitmirror`): blobless bare mirrors under `Root/<hash of key>.git`, fetched by commit id into `refs/cp/<sha>` so a force-pushed-away commit stays diffable. `ListTree` reads trees only. `transform.yaml` is the one blob fetched on demand. Tests prove a mirror holds no blobs and that reading the spec fetches exactly one.
- **Credentials**: a short-lived token goes to git through the child's environment (`CP_GIT_TOKEN`) and a credential helper, never argv; clone URLs must be https without userinfo; only https is allowed unless `AllowFileProtocol` (tests). Every git call has a fixed environment with no user or system config, no hooks, no prompts. **This host has git 2.25**, which lacks `GIT_CONFIG_COUNT`, `--no-write-fetch-head` and `--no-lazy-fetch`; the code avoids them (it sets `GIT_NO_LAZY_FETCH=1` for newer gits). A lookup of a missing commit may attempt a lazy fetch on old gits.
- **`watch.Lint`** compares a valid spec with the commit's file list (missing Dockerfile or context, a pattern that matches nothing, a service that watches nothing). Phase 3 runs it on every push so its errors fail the check run.
- **CLI**: `transform config validate [file]` (exit 1 on errors; checks paths against HEAD when in a git repo), `transform config schema`, `transform why [service] [--base REV] [--head REV] [--repo DIR] [--files]`. Tested in-process and by running the built binary.
- **Known limits, on purpose:** files in a build context that no watch pattern selects do not trigger a rebuild (that is the user's choice, and `config validate` does not second-guess it); `refs/cp/*` accumulate in mirrors until the Phase 11 cleanup job; keys never fetch blob contents, so a file replaced by identical content under the same path is correctly unchanged but a symlink target change is seen only if the link's own blob changes.

**2. Store + API foundation + auth.**
- All migrations, sqlc, the HTTP server, OpenAPI skeleton, problem+json, slog, `/healthz`, `/readyz`, `/metrics`.
- Identity OIDC login, JWT and API-key verification, sessions, orgs, members, RBAC.
- `tests/support/fakeoidc` (issuer + JWKS + introspection).

**Phase 2 status: DONE.** What was built, and what a later phase must know:
- **Schema** (`internal/store/migrations`, goose; queries in `internal/store/queries`, sqlc into `internal/store/db`): all tables for Phases 2-6 exist now, so later phases add code, not tables. **Tenant rule, enforced by the database:** every tenant table has `org_id`, and children reference parents through `(org_id, id)`, so Postgres itself refuses a row that points at another organization (tested statement by statement). Every tenant query takes the org id. A GitHub installation can belong to one organization only. At most one successful build per `(service, content_key)` (the build cache).
- **Org slug is a DNS label** (3-30 chars, lowercase, no `--`, a reserved list) because it becomes part of service hostnames in Phase 8.
- **Accounts are keyed by the identity `sub`.** A user row is created the first time a subject is seen (login, bearer token, or API key). Profile fields are display-only and refreshed at login; an ID token without an email never erases a stored one.
- **Auth** (`internal/auth`): three credentials, in this order: `Authorization: Bearer <JWT>` (verified locally against identity's JWKS: RS256/ES256 only, iss, aud, exp required, `token_use=access`, scope `api:full`; one rate-limited refresh on an unknown `kid`), identity API keys (introspected, cached by key hash for 60 s, 5 s negative, bounded; a revoked key works for up to 60 s), and the session cookie. **An Authorization header never falls back to the cookie**, so CSRF cannot reach bearer routes. Identity being down is 503, never 401, and never logs anyone out. All token failures return one identical 401 body.
- **Browser login:** authorization code + PKCE (S256), `state` bound to the browser by a sealed single-use cookie, nonce and audience checked on the ID token, `return_to` restricted to local paths. Sessions are 32 random bytes in a cookie; only the SHA-256 is stored. Cookie sessions need `X-CSRF-Token` (HMAC of the session, from `GET /api/v1/me`) and a matching `Origin` when sent.
- **Tenancy in the API:** `requireOrg` returns the **same 404** for a missing organization and one you are not in. 403 only for members with too little rights. Platform admins get no implicit access to any organization (support access would be a separate, audited feature). Member emails are visible to admins and owners only. Roles: viewer < developer < admin < owner; only owners grant or change ownership; the last owner can never leave or be demoted (owner rows are locked in the transaction, tested with concurrent demotions).
- **Operability:** problem+json everywhere, request ids, access logs by OpenAPI operation id (never the raw path or query), Prometheus metrics on a separate loopback listener, `/healthz` (no dependencies) and `/readyz` (database), graceful shutdown, session pruning every 10 minutes, `transform-cp migrate`.
- **Known limits, on purpose:** adding a member needs the person to have signed in once (invitations come later), and "no such user" tells admins whether an email has an account; org creation is capped at 10 owned organizations until Phase 11 quotas; identity `sub` is the only user key (GitHub linking arrives in Phase 3); there is no `/auth/logout` page (logout is `DELETE /api/v1/session`); OpenAPI is 3.0.3 because oapi-codegen's 3.1 support is incomplete.
- **Tests:** `tests/integration/api` boots the whole server on a real Postgres and a fake identity provider (`tests/support/fakeoidc`); one container per test run, one database per test. Mutation checks confirmed the suite fails when the owner lock, the 404-vs-403 rule, org-scoped lookups, CSRF, email hiding, owner-only grants or the last-owner rule is removed.

**Phase 3 status: DONE.** What was built, and what a later phase must know:
- **GitHub client** (`internal/gitprovider`, thin `net/http`, no go-github): App JWT (RS256), installation tokens **scoped by purpose** (`ScopeResolve` = contents:read + checks:write + metadata:read; `ScopeBuild` = contents:read + metadata:read only, because builders run untrusted code), cached per (installation, scope), renewed 5 minutes early, single-flighted, and dropped and retried once on a 401. Rate limits become `RateLimitError{RetryAfter}`; the pipeline turns them into River snoozes (no attempt burned). Errors never carry response bodies or tokens.
- **Webhook** (`internal/githubhook`, `POST /webhooks/github`): HMAC-SHA256 over the raw body in constant time (SHA-1 header refused) before anything is parsed; deduplicated on `X-GitHub-Delivery`; the push row and its River job are written in **one transaction**; 202 immediately. Events for tags, deleted branches, unmapped branches, unknown repositories and a mismatching installation are acknowledged and not stored. Installation `deleted`/`suspend`/`unsuspend` keep our copy in step. Bodies, signatures and tokens are never logged.
- **Connect flows** (`internal/githubauth`, one callback `/auth/github/callback`): state is a sealed, single-use, 10-minute cookie (purpose, user, org); a callback only completes in the browser that started it and as the same signed-in user. Installing verifies via `GET /user/installations` that the user can access the installation, re-checks the admin role at the callback, refuses an installation already bound to another organization, and never stores the GitHub user token. Sign in with GitHub for an unlinked account goes through identity first, then links. One GitHub account per user, one user per GitHub account.
- **ResolvePush** (`internal/pipeline`): spec at the pushed commit from a blobless mirror, `watch.Decide` per (service, environment), builds created or reused (`builds_inflight_idx` makes one queued/running build per content key), decisions written with their resolved specs, one transaction per resolve. A bad or missing spec, a missing commit, or a removed installation is a **permanent** failure (push `failed`, check run `failure` with line annotations, nothing deploys); other errors retry with backoff and settle as failed on the last attempt. Pushes to one branch decide **one at a time** (advisory lock) and a push re-checks inside the lock whether a newer push has begun: a stale push writes nothing. A newer push cancels **queued** builds only older pushes wanted (running builds finish and feed the cache). Services missing from the spec are **orphaned only by default-branch pushes**, so a feature branch cannot retire production. `[skip deploy]`, tags, deleted and unmapped branches are ignored. Check runs are best effort and never block a deploy; markdown in them escapes hostile file names.
- **API** (OpenAPI regenerated): list installations (with `connect_path`), list repos of an installation (with whether each is already a project), import a project, archive, add environment (branch validated like `git check-ref-format`), push timeline with decisions. `config_path` must be a clean repo-relative path. All admin routes 403 below admin and 404 across organizations; archived projects disappear from every read. A repository belongs to one project for good (re-importing your own archived one revives it).
- **Known limits, on purpose:** no build or deploy happens yet (a placeholder `build` worker exists so jobs validate; Phase 5 replaces it and runs the `build` queue in the worker role); import resolves only the default branch; no environment delete/rename; repo listing is not paginated (capped at 5000); a push whose commit GitHub already removed fails rather than guessing; the mirror cache has no eviction yet (Phase 11); webhooks for repositories added to an installation after import need no handling because repos are read live.
- **Dependencies/ops notes:** River migrations run with the goose ones (`store.Migrate`); the schema round-trip test ignores `river_*` tables. Tests use `tests/support/fakegithub` (App JWT verification, scoped expiring tokens, check runs, OAuth, install page, and real git over smart HTTP via `git http-backend`). Mutation checks confirmed the suite fails without: the webhook signature check, the installation-mismatch check, the user-can-access-installation check, the one-org-per-installation rule, the OAuth state comparison, the role re-check, default-branch-only orphaning, superseded-build cancellation, and the in-lock stale-push re-check.

**3. GitHub + push resolution.**
- The GitHub App: webhook, installation flow with user verification, user linking, project import, cached installation tokens.
- River and the `ResolvePush` job: fetch mirror → parse spec at head → decisions → reuse a cached build or enqueue `Build` → check run with a per-service table (deployed / skipped and why).
- The supersede rule.
- `tests/support/fakegithub` (httptest: tokens, check runs, deployments, user installations; git served via `git http-backend`).

**Phase 4 status: DONE.** What was built, and what a later phase must know:
- **PKI** (`internal/pki`, `transform-cp ca init`): ECDSA P-256 CA in a directory (key mode 0600, enforced at load; never replaced). Agent certificates are clientAuth-only with the agent id as CN; the gateway certificate is serverAuth-only. Host rows **pin the certificate fingerprint**, so re-enrolling (`hosts enroll --rotate`) revokes the old certificate without a revocation list. Certificates last one year (rotation is manual for now).
- **Gateway** (`internal/agentgw`): TLS 1.3 with required client certificates, 4 MiB message cap, keepalive limits, 10 s to say Hello, 45 s of silence ends a session. Admission needs: valid certificate, CN equal to the Hello's agent id, an enrolled and enabled host, and the pinned fingerprint; every refusal looks the same. One session per host; a new connection replaces the old one and interrupts what the old one was running. Hello contents are bounded (apps, strings) before they are stored.
- **Outbox** (`agent_commands`, migration 00007): `Gateway.Submit(host, command, deadline)` -> request id; statuses `pending -> sent -> accepted -> succeeded|failed|canceled|interrupted|expired`. Ordered per host, delivered by exactly one session, `skip locked` claims. After a reconnect commands that were `sent` but never accepted go again; **accepted ones become `interrupted` and are never retried here** (the agent cancels its work when a stream ends, so whether it finished is unknown; the deployer in Phase 6 decides). Replies are scoped to the replying host (an agent cannot answer another host's command), terminal states are final, results/errors are bounded. **Payloads are sealed at rest (AES-GCM, bound to the request id) and erased when the command ends**, because Phase 6 deploys carry secret values. `Observer` hooks (`CommandChanged`, `HostEvent`) are where Phase 6 attaches.
- **Reconcile and telemetry:** every Hello replaces the `host_apps` snapshot and compares it with `port_allocations` (agent app name `s-<12 hex of service_env id>`, see `agentgw.AppName`); differences are recorded as a `drift` host event (unknown, missing, not running) and never acted on. Metrics are stored at most once per 5 s per host (24 h retention, pruned by the janitor), containers capped at 500. Host events keep a short history (connected, disconnected with reason, drift).
- **Logs** are not queued: `Gateway.OpenLogs` needs a live session, streams chunks (the agent masks secrets), ends with the agent's final answer, cancels on `Close`, and drops a reader that cannot keep up instead of blocking the host.
- **Multi-replica:** sessions are rows in `agent_sessions` with a heartbeat; submit/cancel/kick/log requests reach the holding replica through the authenticated peer API (bearer token, constant-time compare), with a 5 s sweep as the fallback if a wake is lost. A janitor on every replica reaps sessions that stopped refreshing, marks hosts offline and interrupts their accepted commands.
- **Operations:** `transform-cp ca init`, `hosts enroll|list|disable|enable`; `GET /api/v1/hosts`, `GET /api/v1/hosts/{id}`, `POST .../disable|enable` (platform admins; audited with no organization); Prometheus `cp_agents_connected`, `cp_agent_commands_*`, `cp_agent_messages_total`.
- **Known limits, on purpose:** no automatic certificate renewal; the server certificate is loaded once at start; the peer API is plain HTTP unless the advertise URL is https; `Hello.host {cpus, mem_total, private_ip, labels}` and the other additive proto fields arrive in Phase 7 (memory total comes from metrics until then); there is no per-host rate limit beyond message size, metrics sampling and progress sampling; drift is only recorded. The real agent is tested without deploying containers (status, logs of a missing app, metrics, reconnect, revocation): container deploys are exercised end to end in Phase 6.
- **Tests:** `tests/integration/gateway` runs real mutual TLS against Postgres with a scriptable fake agent (`tests/support/fakeagent`) and the **real Rust agent** (skipped when `host-agent/target/release/transform-agent` is not built); two replicas on one database cover peer wake, cancel, kick, log proxying, moves between replicas and a crashed replica. Mutation checks confirmed the suite fails without: the pinned-fingerprint check, the CN-versus-Hello check, the disabled check (at connect, at submit, and in the heartbeat), reply scoping to the host, payload erasure, the replaced-session rule, interrupting old work on replace, redelivery after reconnect, the peer token check, metrics rate and size limits, Hello bounds, and slow-log-reader handling.

**4. Agent gateway.**
- mTLS gRPC server.
- A control-plane CA with `transform-cp hosts enroll <name>`, which writes `agent.pem`, `agent.key` and `ca.pem` once. The cert CN must equal the host's `agent_id`, and the fingerprint is checked so revocation works.
- Hello reconcile (drift → event), heartbeat timeout (45 s) → offline, a durable command outbox that resumes on reconnect, metrics ingestion.
- Multi-replica: a command is sent by the replica in `agent_sessions`, via an internal authenticated peer HTTP call. Log streams are proxied the same way.
- Integration test: the **real Rust agent** (`../host-agent/target/release/transform-agent`) connects with enrolled certs.

**5. Build workers + registry.**
- `transform-cp worker` claims `Build` jobs. For each build:
  - a shallow fetch of the sha with an installation token in a fresh temp dir;
  - BuildKit with the dockerfile frontend, running in a **per-build rootless buildkitd container** with CPU, memory, disk and time limits, egress-only networking (no internal or metadata IPs) and no host mounts;
  - push to `registry/<org>/<service>@sha256`.
- Static builds run the build command in the user's image without network-after-install, then tar the output, upload it to S3, and record its sha256.
- Logs stream live (SSE) and are archived to S3. Cancel kills the build.
- Per-org concurrency uses a semaphore row; over the limit, the job snoozes.
- The registry uses token auth issued by the control plane (`/v2/token`): builders get push access to their org's repos only; hosts get short-lived pull tokens.

**Phase 5 status: DONE.** What was built, what differs from the plan above, and what a later phase must know:
- **Worker role** (`transform-cp worker`, `internal/server/worker.go`, `internal/build`): a River queue runs `Build` jobs; a build is **claimed** by one worker (`ClaimBuild`: queued, or running with a heartbeat older than 60 s), heartbeats every 10 s, and every write of a result is guarded by `worker = me`, so a worker that lost its claim (or a dead one that wakes up) cannot change a build. Per-organization concurrency is counted over live heartbeats under an advisory lock, so it holds across workers and survives crashes; over the limit the job **snoozes** (no attempt used). Outcomes: user failures (`build`, `timeout`, `oom`, `disk`, `limit`, `source`, `config`) are final; infrastructure trouble puts the build back in the queue and River retries (3 attempts), and only the last attempt records a generic `internal` failure, so internals never reach users. Cancel: a queued build is canceled at once; a running one is told through the heartbeat and its builder is torn down.
- **Source**: `gitmirror.Checkout` fetches one commit with `--depth=1` using the build-scoped installation token (never in argv, never in the checkout), writes plain files, **removes git data**, ignores hooks, filters and submodules, and enforces a size cap. Before BuildKit sees a path, `SafeJoin` refuses a Dockerfile or context that is, or goes through, a symlink.
- **Isolation** (`DockerBuilder`): per build a rootless BuildKit container with CPU, memory+swap, pids limits, read-only root, all capabilities dropped except SETUID/SETGID (newuidmap), no host mounts, no Docker socket, a size-limited tmpfs for scratch, no published port (BuildKit is reached with `docker exec`), IPv6 off, public DNS. **Egress policy**: a helper container that shares the builder's network namespace and holds NET_ADMIN (the builder never does) adds `prohibit` routes for every private/loopback/link-local/CGNAT/multicast/reserved range and the network gateway, verifies the count, and exits, before the builder is used; steps run unprivileged and cannot change routes. The shared network is created with inter-container traffic off and is verified (label, not internal, ICC off) rather than trusted. Verified against the real thing: metadata, the host, RFC 1918, CGNAT and multicast refused at once ("Permission denied"); the public internet reachable; routes and NET_ADMIN unavailable to steps; no Docker socket.
- **Deviations from the plan text**: (1) the builder **does not push**: it exports the image to the worker, which pushes with its own ticket, so a build never holds a credential or a route to the registry; (2) there is no egress proxy: policy is routes, so it filters by destination address, not by host name, and a build has unmetered public bandwidth; (3) static builds run the whole command with the same egress, there is no "no network after install" phase because `transform.yaml` has one command; (4) the scratch disk limit is a tmpfs, which counts against the memory limit, so effective scratch is `min(DISK, MEMORY)`; (5) the token endpoint is `/registry/token`, not `/v2/token`, so the registry can share a host name with the api.
- **Registry** (`internal/registry`): the stock `registry:3` configured with the printed `jwks` block. The control plane signs ES256 tokens; clients present a **ticket** (HMAC-signed, expiring, derived from `CP_SESSION_SECRET`) as the Basic password and get a token narrowed to what the ticket grants. Repositories are `<org id>/<service id>`; a push ticket covers `<org id>/*` only, a pull ticket one repository (`registry.PullGrants`, `registry.DockerAuth` are what Phase 6 puts in `DeployContainer.registry_auth`). Tested against the real registry: other organizations, other services, pull tickets used to push, expired, forged, foreign-secret, and tokens signed by another key are all refused.
- **Outputs**: images are tagged `b-<first 8 of build id>` and recorded by digest (`builds.image_digest`, `image_size`); static sites are re-packed into a **reproducible** `tar.gz` (normalized owner, times and modes; links dropped and reported; traversal refused; caps on bytes and files), stored at `artifacts/<org>/<service>/<sha256>.tar.gz` (`build.ArtifactKey`), recorded as `artifact_sha256`. Logs stream into `build_logs` (4 KiB per line, cap per build, tokens redacted), are followed over SSE or NDJSON, and are archived to `logs/<org>/<build>.ndjson` when the build ends.
- **For Phase 6**: `Runner.Finished` is the hook for "build done" (check runs and deployments are not updated by the worker yet); `registry.Tickets.Mint` + `PullGrants` make pull credentials; `blob.Store.PresignGet` makes the artifact URL for `DeployStaticSite` (S3 only: the directory store cannot presign).
- **Known limits, on purpose**: no layer cache between builds (each build is a fresh builder; base images are pulled every time, so Docker Hub rate limits apply until a pull-through mirror is configured); tags `b-*` are never garbage collected; the worker needs the Docker socket, which is root on its host (dedicated builder machines; a microVM builder replaces `DockerBuilder` behind `build.Builder` in Phase 11); the builder container runs with `seccomp=unconfined` and `apparmor=unconfined` because rootless BuildKit needs user namespaces; no build-time secrets; no rate limit on `/registry/token`; the registry client library refuses a token endpoint at a private IP literal (use a host name); LFS files stay pointer files; build quotas per organization beyond concurrency are Phase 11.
- **Tests**: `tests/unit/{registry,blob,build,gitmirror,config}`; `tests/integration/builds` (claims, limits, cancel, takeover, retries, source failures, rate limits, static, log caps and redaction, against Postgres, a fake GitHub serving real git, and a registry that checks tokens); `tests/integration/builder` (real BuildKit: images, build args, targets, failures with output, static sites, limits for time, scratch, memory, processes, cancellation, **network isolation**, the janitor, network adoption rules, and the whole push-to-image path through River and a real token-auth registry; needs Docker Hub for the tests that start from `busybox`); `tests/integration/registry` (the real registry and S3); `tests/integration/api` (builds API, SSE logs, RBAC matrix, token endpoint). Mutation checks confirmed the suite fails without: ticket signature and expiry checks, grant scoping and narrowing, archive and image path validation, Dockerfile quoting and image-name checks, `.git` removal, symlink refusal, source cap, log redaction and cap, org concurrency, the worker guard on every result write, takeover of dead workers, cross-organization reads and cancels, the developer role for cancel, every egress route class (metadata, private, the host), inter-builder isolation and the janitor.

**6. Deploy orchestration + secrets.**
- Placement: label match, then free memory and CPU from reservations, then spread. Host port allocation is in `20000–29999` per host.
- The control plane assembles `DeployContainer`: image by digest; env plus decrypted secrets with `secret_keys`; the health check from the spec; `registry_auth` = pull token. Static services get `DeployStaticSite` (presigned artifact URL, `sites/<org>/<service>` prefix).
- The deployment state machine is driven by Progress, Result and Error messages. Success advances `service_envs` and sets the GitHub deployment status. Failure leaves the pointer unchanged (the agent already rolled back) and records its log tail.
- Manual deploy, `--force`, and rollback (redeploy a previous build without rebuilding). Env and secret edits make a new release (redeploy, no build).
- Secrets use envelope encryption, are write-only in the API, and never reach logs.

**Phase 6 status: DONE.** What was built, what differs from the plan above, and what a later phase must know:
- **Pipeline to deployment.** `decisions → deployments` is idempotent (unique `decision_id`). "redeploy" decisions are planned inside the resolver's transaction; "build" decisions when the build succeeds (`Runner.Finished` → `jobs.BuildFinished` → `PlanDeploys` job); a 30 s periodic `Sweep` plans anything missed and re-enqueues stuck deployments. `PlanTx` (under `LockServiceEnv`) records a deployment as `superseded` when a newer push already has one, else supersedes older pending ones and enqueues the River `Deploy` job in the same transaction. A unique partial index allows one `in_progress` deployment per service environment.
- **`Deployer.Run`** is crash-resumable: `start` (one transaction: snooze if busy; cancel; skip an identical release unless forced; place; allocate the port under an advisory lock; recompute the release key with the current `env_version`; record the target with `request_id = c-<uuid>`), `dispatch` (assemble the command, `Gateway.SubmitAs`, idempotent per id), `await` (poll the outbox row: progress events, cancel forwarding, re-dispatch if the row is gone, overall timeout), `complete` (one transaction: finish, advance `service_envs` on success, free or keep ports, tell the old host to stop after a move; messages and the 8 KiB log tail are redacted of secret values). `Abandon` on the last River attempt writes a generic failure. An interrupted command is reported failed (no automatic retry).
- **Secrets** (`internal/secrets`): per-organization data key (AES-256-GCM) wrapped by a key ring (`CP_SECRETS_KEYS`); values bound by AAD to organization, service environment and name; the data key bound to its organization and key id; DEKs cached 5 min and created race-safely; `Rewrap` for rotation; `transform-cp secrets keygen|rewrap`. Write-only API, key names only in the audit log, `PORT` and `TRANSFORM_*` reserved, 200 variables, 4096 bytes each.
- **Placement** (`internal/deploy/place.go`, pure): online, all labels match, CPU and memory (90%) fit by reservations (default 0.25 CPU / 256 MiB; unknown capacity is not enforced and ranks last), then sticky host, least utilized, fewest apps, name. Hosts get `labels`, `cpus`, `mem_total`, `private_ip` from `PATCH /api/v1/hosts/{id}/settings` (platform admin); environments get `host_selector`.
- **API**: service-env list and detail, deployments (list, create = redeploy or rollback, detail with events and targets, cancel), env variables, project deploy (a manual push with `force`), environment selector, host settings. All org-scoped through `requireOrg`; the same 404 for non-members.
- **Deviations from the plan text**: (1) the static-site prefix is `<prefix>/<org id>/<service env id>`, not `sites/<org>/<service>`, so environments of one service cannot collide; (2) resources are used for **placement only**: the proto has no limit fields until Phase 7; (3) a service with a port and no `run.health` gets a TCP check on its host port; (4) the stop sent to the old host after a move is queued without a deadline, so it still happens when that host comes back; (5) several `port_allocations` rows may exist for one service environment during a move; (6) host capacity is entered by an admin until the agent reports it (Phase 7); (7) GitHub deployments need the `deployments: write` permission on the App (`gitprovider.ScopeDeploy`); (8) `release_key` hashing canonicalizes the runtime spec first, because Postgres `jsonb` reorders keys (this once made unchanged services redeploy).
- **Agent fix found by the real-agent test** (host-agent): pulls of `repo@sha256:...` sent a `tag` as well and Docker refused them; digest references now take no tag (`docker::split_image`, tests in `host-agent/tests/unit/image_ref.rs`). The release binary was rebuilt.
- **For Phase 7**: add the resource, network and `host_ip` fields additively; the control plane already knows each service's `run.resources` and the host's `private_ip` (`assemble.go` is where they go in). For Phase 8: `deployment_targets.port` + `hosts.private_ip` + `service_envs.current_deployment_id` are the routing table.
- **Known limits, on purpose**: no CPU or memory limits and no per-organization network yet (Phase 7); the edge is not built (Phase 8); no automatic retry of an interrupted deployment; only one host per deployment (no replicas); log tails come from the agent as sent, redacted only of values the control plane knows.
- **Tests**: `tests/unit/{deploy,secrets}`; `tests/integration/deploy` (23+ scenarios over Postgres, a fake GitHub and a fake agent: first push, secrets and redaction, failure and port release, env-change redeploys, labels, spread, capacity, waiting, moves, supersede, late builds, the sweep, cancel, silent hosts, lost connections, manual deploys and rollbacks, static sites, skipped identical releases, the role matrix, vault properties and rotation, `SubmitAs` idempotency, `Abandon`) and `TestARealAgentRunsWhatTheControlPlaneDeploys` (the real Rust agent, real Docker and the real token-auth registry: deploy, variable change replaces the container on the same port, a crashing version is rolled back with its log tail and no secret leaked). Mutation checks confirmed the suite fails without: release-key canonicalization, sticky placement, memory headroom, label and offline filters, reservation accounting, reserved names, the missing-secret check, secret flags, health defaults, each AAD binding of the vault, rewrap, secret redaction in responses, the role levels, variable limits, env-change redeploys, rollback ownership and build status checks, pointer safety on failure, port release, host output redaction, the identical-release skip, pull credentials, cancel forwarding, stickiness, the stop after a move, the old port release, the silent-host timeout, the newer-push guard in the planner and in the sweep query, and port uniqueness. Survivors that are covered by a second line of defense on purpose: the one-in-progress check in `start` (the unique index also refuses it) and the planned-twice query filter (the unique `decision_id` index refuses it).

**7. Agent protocol additions** (Rust, in `host-agent/`; follows the agent's rules, tests in `host-agent/tests/`). These are the fields and hardening listed above, plus Docker tests for limits, network isolation and private-IP binding.

**Phase 7 status: DONE.** The protocol additions, the agent side (`host-agent/`) and the control plane's use of them:
- **Protocol** (`proto/deployer.proto`, additive only; old agents and old control planes keep working): `PortMapping.host_ip`; `Resources{nano_cpus, memory_bytes, pids_limit}` and `DeployContainer.resources`, `.network`, `.labels`; `HostInfo{cpus, mem_total, private_ip, labels}` and `Hello.host`. Zero or empty always means "none / unknown", so a message from a Phase 6 peer behaves as before.
- **Agent** (`src/isolation.rs`, `src/host.rs`, `src/docker.rs`, `src/deploy.rs`; the rules are pure functions with unit tests): every container gets `no-new-privileges` and loses `NET_RAW`, `MKNOD`, `SYS_CHROOT`, `AUDIT_WRITE` and `SETFCAP`; limits are applied (memory with swap disabled, CPU, pids); a `network` group becomes the Docker bridge `transform-net-<group>` (created on first use, safe against two deploys racing, and a same-named network the agent did not make is refused); ports are published on `host_ip` and the health check connects there; reserved `transform.*` labels are refused; every request is validated before anything is touched. The agent describes its machine in Hello (CPU count, memory, private address from `--private-ip` or detected if it is a private one, labels from `--labels`). A bug found by the Phase 6 real-agent test is fixed too: digest references no longer get a tag.
- **Control plane**: `Assemble` sets `host_ip` (the host's private address, else `127.0.0.1`, never "every interface"), `resources` (the reservation placement counted: the spec's, else 0.25 CPU / 256 MiB; `CP_CONTAINER_PIDS` for pids, default 1024) and `network` (the organization id, so each organization has its own network on every host). Hello's host description is validated (`internal/hostinfo`: ranges, loopback / link-local / multicast addresses refused, labels checked, bad fields dropped not repaired) and stored; `hosts.overridden` records which fields an administrator set by hand, and neither Hello nor the metrics report replaces those (clearing a value in `PATCH /api/v1/hosts/{id}/settings` hands it back to the host).
- **Deviations / decisions**: (1) isolation is per organization, not per project; (2) undeclared resources are limited to the default reservation (256 MiB, 0.25 CPU), because an unlimited container on a shared host makes the reservation meaningless; services that need more declare it in `transform.yaml`; (3) the agent does not touch the host firewall: reaching the host, the private network and cloud metadata through NAT is blocked (or not) by host firewall rules, which the operator owns; (4) host labels reported by the agent and set by an administrator share one field; a hand-set value stays until the whole field is cleared by an administrator; (5) there are no per-container disk or I/O limits.
- **Known limits**: containers of one organization share one network, so a compromised service reaches its organization's others; a published port is reachable by anything that can reach the private address (the edge router is the intended client, restrict the rest in the host firewall).
- **Tests**: `host-agent/tests/unit/{isolation,host,image_ref}.rs`; `host-agent/tests/isolation.rs` (real Docker: every limit read back from Docker and from the kernel's cgroup and capability bounding set, same-group reach, cross-group refusal by name and address, concurrent creation, bound address with a health check that can only pass on it, refused requests leaving nothing behind, a foreign network, Hello); `tests/unit/{hostinfo,deploy}`; `tests/integration/deploy` (reports, overrides, nonsense in a Hello, the command fields) and `TestARealAgentRunsWhatTheControlPlaneDeploys` (the real agent now also checked for published address, limits, hardening and network).

**8. Edge router.**
- The `transform-cp edge` role: `<service>-<org>.<platform-domain>` and verified custom domains (TXT challenge) route to `private_ip:host_port`, and static sites are served from S3.
- certmagic: a wildcard cert via DNS-01, plus on-demand TLS **only** for verified domains.
- Routes come from LISTEN/NOTIFY with a full resync every 60 s. Passive health checks, request ids and access logs.

**Phase 8 status: DONE.** `transform-cp edge`, the domains API and what feeds them:
- **Schema** (migration 00011): `deployment_targets.host_ip` (where the container was published, fixed at placement); `domains.kind` (`platform` | `custom`), `verification_token`; a unique index on the hostname of *verified* domains only, so an unverified claim can never lock the real owner out; triggers that `NOTIFY transform_routes` when domains or a service environment's current deployment change.
- **Names**: stored once per service environment as a `platform` domain row, assigned by the deployer after the first success and backfilled by the sweep (api role); the edge role is read-only. Collisions get the first six hex characters of the service environment id; long names are shortened with a six-character hash to fit one DNS label.
- **API**: list (viewer), create / verify / delete (admin); DNS TXT challenge `_transform-challenge.<host>` = `transform-verify=<token>`; at most 10 custom names per service environment; hostnames are validated (no IPs, single labels, platform-domain names, reserved suffixes).
- **Router** (`internal/edge`): atomic route table loaded by a `LISTEN` connection (debounced, reconnecting) with a full resync every `CP_EDGE_RELOAD_INTERVAL`; reverse proxy with request ids, forwarded headers that clients cannot forge, websocket and streaming support, access log without query strings or headers, Prometheus metrics, passive health (circuit breaker per upstream counting only connection failures); static sites from S3 (own minio-go reader, because the control plane's blob keys refuse `_next` and `.well-known`), GET/HEAD, ranges, ETag, custom 404 page, traversal and the agent's manifest refused.
- **TLS** (certmagic): `off`, `files` (reloaded when the files change) or `acme`; in `acme` mode certificates are obtained on demand **only** for names in the route table, platform names use a wildcard from DNS-01 (Cloudflare); HTTP→HTTPS redirect only for served names; the HTTP-01 / TLS-ALPN challenge paths work.
- **Deviations / decisions**: (1) platform names are stored, not computed, so they never change and collisions are settled once; (2) no `--` separator in names, since `<service>-<org>` is unambiguous enough given the stored collision handling; (3) only Cloudflare for DNS-01; (4) `CP_EDGE_ACME_AGREE` must be set explicitly; (5) a route needs a succeeded current deployment, so a failed deploy leaves the previous one serving; (6) the router trusts `host_ip` stored on the target, not the host's current address.
- **Known limits**: no periodic re-verification of custom domains; domains move between organizations only after deletion; `files` mode serves one certificate; no rate limiting (Phase 11); one upstream per route; real CA issuance is untested (a fake issuer signs with a test CA); the wildcard/on-demand split used for certificate *renewal* is not covered by a test (handshakes are).
- **Tests**: `tests/unit/edge` (names, hostnames, breaker, proxy behaviour with real upstreams, static site rules), `tests/unit/config/edge_test.go`, `tests/integration/edge` (static sites from a real S3 server, certificates with a fake issuer, files-mode renewal), `tests/integration/deploy/edge_test.go` (deploy → platform name → request reaches the upstream; custom domain claim / verify / delete with every role; squatting; collisions; no route before a deployment; NOTIFY and timer reloads; static site prefix; TLS redirect).

**9. CLI `transform`.**
- `login`: loopback + PKCE against identity, tokens stored at mode 0600.
- `link`, `status`, `deploys`, `logs -f`, `deploy [--force]`, `rollback`, `env set|unset|list`, `why`, `config validate`, `hosts` (admin).
- Output is human-readable by default, with `--json`.

**Phase 9 status: DONE.** The `transform` command, in its own module `../cli` (as the user asked), with the code it shares with the control plane in `../core`:
- **Layout change**: `spec`, `glob`, `watch` and `gitmirror` (with their tests and the git fixture builder) moved from `control-plane/internal` to the public module `transform-deploy/core`, because Go does not let one module import another's `internal` packages. `control-plane` and `cli` both `require` it through `replace ../core` (no `go.work`, so `go tool` and plain `go build` work in each). Each module has its own `Makefile` (`lint`, `test`, `check-layout`: the tests-live-in-`tests/` rule applies to all three) and `.golangci.yml`. `control-plane/tests/support/gitrepo.go` now re-exports the fixtures from `core/tests/support`.
- **Commands**: `login` (browser: authorization code + PKCE S256 over a loopback redirect, RFC 8252; `--no-browser` prints the address; `--with-token` reads an API key from stdin), `logout` (revokes the refresh token at the provider), `whoami`, `link` (finds the project from `origin`, kept in `.git/transform-link.json`, mode 0600, never committed), `status`, `deploys`, `deploy [service...] [--force] [--env] [--wait]` (starts a push, prints each service's decision and why, follows builds and rollouts), `rollback <service> [--to ID]` (redeploys the previous successful build without rebuilding), `logs <service> [-f] [--tail] [--since] [--build | --build-id]`, `env list|set|unset`, `domains list|add|verify|remove`, `hosts [enable|disable]`, plus the existing `why` and `config`. Every command accepts `--json`, `--server`, `--org`, `--project`. Exit codes: 0 ok, 1 failure, 2 usage.
- **Sign-in**: `GET /api/v1/cli/config` (new, unauthenticated) tells the command which identity provider, audience and scopes to use. The command registers itself once per provider as a public client (RFC 7591) with redirect URIs for eight loopback ports (identity matches redirect URIs exactly), asks for `resource=<audience>` (RFC 8707) and `offline_access`, refreshes the access token when it is within 30 s of expiring (and once more if the server says 401), and never prints or logs a token, code or state. `TRANSFORM_TOKEN` (+ `TRANSFORM_SERVER`) signs in without a stored login, for CI.
- **Safety**: `https` is required except to this machine (also for the identity provider the server names); the HTTP client never follows a redirect to another host with a token; the state value is compared in constant time and a wrong one neither finishes nor breaks the login; the credentials file is written atomically with mode 0600 in a 0700 directory; control sequences (ANSI/OSC/C1) are stripped from anything that came from a build log, a container or the server (`--raw` for logs turns it off); secrets are only ever read from stdin.
- **New API**: `GET /orgs/{org}/service-envs/{id}/logs` (viewer): the running container's output read live from the host's agent as NDJSON (`tail` default 100, `follow`, `since`), 409 `not_deployed` / `no_logs` (static) / `host_offline`. The agent masks secret values; nothing is stored. This was pulled forward from the dashboard's plan.
- **Deviations / decisions**: (1) the CLI has its own response types instead of generating them from `openapi.yaml`, so it does not depend on the server module (the real-binary tests check that they agree: that is how a wrong `GET /deployments/{id}` shape was found); (2) `rollback` picks the newest succeeded deployment whose build differs from the current one, among the last 100; (3) `deploy` follows only the services it names when given names, but the push itself is always for the whole environment; (4) no shell completion yet; (5) concurrent runs that both refresh a rotated refresh token can race; the loser is told to sign in again.
- **Known limits**: Windows is untested (the browser opener and `git` calls are written for it but nothing ran there); `logs --since` uses the local clock; `hosts` needs a platform administrator; refresh-token reuse detection at the provider can sign a user out if two commands refresh at once.
- **Tests**: `cli/tests/unit/cli` (login with a fake identity provider: PKCE, state, denial, timeout, refresh, retry on 401, revocation, `TRANSFORM_TOKEN`; every command against a fake control plane: output, JSON, errors, usage; control-sequence stripping; redirect refusal), `core/tests/unit/*` (moved), and in this module `tests/integration/deploy/cli_test.go` (the real binary against a real control plane: link, status, deploy through build and rollout, rollback, logs from a fake agent, env, domains, permissions of a viewer and an outsider, and the whole browser login with a real loopback redirect and a refresh) and `logs_test.go` (the logs endpoint). Mutation checks: 29 changes, all caught after adding the missing tests.

**10-19. Service console and hardening.** See "Service console (Phases 10-19)" below. **The dashboard is on hold: the `transform` CLI is the interface for now, and every dashboard item below waits until the owner says to resume it.** Phase 10 built the backend foundations; the old Phase 11 (hardening and ops) is now Phase 19.

## Service console (Phases 10-19)
The platform so far deploys and observes services through the API and the CLI. This section adds the service console of the dashboard (Core: Deploys, Settings; Monitor: Events, Logs, Metrics; Manage: Compute, Environment, Shell, Disk; Direct actions: Connect, Manual deploy) and the backend each page needs. It replaces the old Phases 10 (dashboard) and 11 (hardening, now Phase 19).

Decisions made with the user:
- **Settings are layered:** `transform.yaml` stays the base; dashboard edits are stored as per-environment overrides and merged on top. The UI shows where each value comes from.
- **Plans are entitlements only, with no billing:** a plans table with limits and feature flags, assigned by a platform admin. A `billing.Provider` seam is left for later.
- **Scaling means manual replicas:** an instance count per service environment, rolling deploys, and load balancing at the edge. Autoscaling is designed for but not built.
- **Logs are stored in Postgres and archived to S3:** a partitioned hot window with trigram search, archived as NDJSON, behind a `LogStore` interface.

### Feature gap analysis (against `master`)

| Feature | Supported today | Missing |
|---|---|---|
| **Deploys**: history, build status, rollback, redeploy | API: `GET/POST .../service-envs/{id}/deployments` (redeploy and rollback), `GET /deployments/{id}` (events and targets), cancel; builds API with SSE logs; CLI `deploys` and `rollback` | UI; build status joined into the deploy list; live updates |
| **Settings**: general, build/start command, branch, health, deletion | Build, health and resources in `transform.yaml` only; environments (name and branch) can be created | Dashboard-editable settings; **start command** (no `run.command`, and no `cmd` in the proto); auto-deploy toggle; environment rename and delete; **service suspend and delete** (orphaned services can't be deleted: no endpoint exists) |
| **Events** | `deployment_events`, `host_events` (platform admins only), `audit_log` with `GET /orgs/{org}/audit` | A per-service timeline; container lifecycle (crash, OOM, restart) is never reported by the agent; no `/events` SSE (it was planned but never built) |
| **Logs** | Build logs stored, followable and archived; runtime logs read **live only** from the agent (`GET .../service-envs/{id}/logs`) | Runtime log **history and search**; a single endpoint for runtime, build and deploy logs |
| **Metrics** | Agent reports host and container metrics every 30 s; stored as `host_metrics` jsonb for 24 h (platform-admin view) | A per-service metrics API and downsampling; **request telemetry** (the edge only has global Prometheus counters) |
| **Compute** | `run.resources` enforced by the agent; placement by reservation | Plans and tiers, instance types, **replicas** (a deployment has one target; an edge route has one upstream) |
| **Environment** | Env vars and secrets API (write-only secrets, envelope encryption), CLI `env` | UI; bulk `.env` import |
| **Shell** | None | Proto, agent exec, WebSocket endpoint, plan gating, audit |
| **Disk** | None | Proto volumes, agent volume driver, sticky placement, plan gating, deletion options |
| **Connect** | Platform hostname and verified custom domains (API and CLI) | One "connect" view (URLs, DNS instructions, deploy hook, snippets) |
| **Manual deploy** | `POST .../projects/{id}/deploy {environment, force}` deploys the head of the branch | A **specific commit**; one service only (today the whole environment resolves); deploy hook URLs |

### Architecture principles (apply to every phase)
1. **Vertical feature slices.** Each feature adds:
   - a migration and sqlc queries;
   - one `control-plane/internal/<feature>` package;
   - OpenAPI operations in `api/openapi.yaml` and their handler in `internal/api`;
   - a CLI command in `cli/internal/cli/cmd_<feature>.go`;
   - a dashboard folder `../web/src/features/<feature>/`;
   - tests under each module's `tests/`.

   Cross-cutting code is only touched through the seams below.
2. **Seams as interfaces**, each with one implementation now:
   - `settings.Resolver`: yaml + overrides → effective spec.
   - `events.Recorder` and `events.Bus`: write, fan-out, SSE.
   - `logstore.Store`: Postgres + S3 now; Loki later.
   - `metricstore.Store`: Postgres rollups now; Prometheus or VictoriaMetrics later.
   - `entitlements.Checker` and `billing.Provider` (no-op stub).
   - `deploy.Strategy`: rolling now; blue-green later.
   - Agent `VolumeDriver` trait.
3. **One source of truth for configuration.** `core/spec` gains `Merge(base *Service, ov *Overrides) *Service` and `ValidateEffective`. The pipeline, the deployer, the API and `transform why` all call it, so release and content keys are computed from the *effective* spec. This changes the canonical form, so bump `canonVersion` (the keys are golden-tested).
4. **The proto stays additive, and capabilities are negotiated.** The agent advertises `exec`, `volumes`, `log_ship`, `container_events` and `command` in `Hello.capabilities` (stored on `hosts`). The control plane never sends a host a command it did not advertise, and placement filters hosts by the capabilities a service needs, so mixed-version fleets keep working.
5. **Entitlements are checked at the edge of every write.**
   - `entitlements.Require(ctx, org, feature)` or `.Limit(...)` returns problem+json `402 plan_required` with `{feature, required_plan}`.
   - The UI reads `GET /orgs/{org}/plan` and shows upgrade badges from the same flags.
6. **Every state change emits an event** through `events.Recorder` in the same transaction as the change. The UI subscribes to one SSE stream instead of polling per feature.

### Phases
Start from `master`: rebase this worktree's branch onto `master` first, since it lacks 10 commits. Number the phases after the old Phase 9 and copy this plan into `control-plane/PLAN.md` (the project convention). As before, each phase ends with `make lint test` in `control-plane`, `cli` and `core`, plus `cargo clippy -D warnings && cargo test` in `host-agent` when Rust changed, and a commit.

#### Phase 10: Foundations (plans, events bus, capabilities, dashboard shell)
- **Plans and entitlements** (`internal/entitlements`; migration `00012_plans`):
  - A `plans` table (`id`, `name`, `limits jsonb`) seeded with `free`, `starter` and `pro`, and `orgs.plan_id` defaulting to `free`.
  - Limits: `max_services`, `max_instances`, `instance_types[]`, `shell`, `disk_max_gb`, `log_retention_days`, `metrics_retention_days`, `concurrent_builds` (which replaces the config constant).
  - Endpoints: `GET /orgs/{org}/plan` (viewer) and `PUT /orgs/{org}/plan` (platform admin, audited).
  - A `billing.Provider` interface with a `Manual` implementation.
- **Instance type catalog** (`internal/compute/catalog.go`, overridable by `CP_INSTANCE_TYPES` JSON): `free` 0.1 CPU / 256Mi, `starter` 0.5 / 512Mi, `standard` 1 / 2Gi, `pro` 2 / 4Gi. Each plan lists the types it allows.
- **Events** (`internal/events`; migration `service_events`):
  - Table columns: `id`, `org_id`, `project_id`, `service_env_id` (nullable), `kind`, `actor_kind`/`actor_id`, `payload jsonb`, `created_at`.
  - Event kinds are a Go registry, mirrored to an OpenAPI enum by a test.
  - `Recorder.Record(tx, Event)` inserts and `pg_notify('transform_events', id)`.
  - A `Bus` listens once per replica, reusing the LISTEN pattern from `internal/edge`, and fans events out to subscribers.
  - `GET /orgs/{org}/events?service_env=&project=&kind=&cursor=` lists events; with `Accept: text/event-stream` it follows them, resuming from `Last-Event-ID`.
  - Existing `deployment_events` and audit writes are mirrored by calling `Recorder` beside them. The old tables are kept; the deployer is not rewritten.
- **Capabilities:** store `Hello.capabilities` in a `hosts.capabilities text[]` column, and add `deploy.Place` filtering by required capabilities (`internal/deploy/place.go` is pure, so extend its input).
- **Dashboard shell** (`web/` at the repository root beside `control-plane/`, React + Vite + TS, TanStack Router + Query, `openapi-typescript` client, `go:embed` served by the api role at `/`; the old Phase 10 pages):
  - Pages: login, org switcher, projects, import repo, push timeline, hosts admin.
  - The service page layout with the user's nav: Core / Monitor / Manage / Direct actions. A **nav registry** (`../web/src/features/registry.ts`: `{id, section, path, requires?: Feature, capability?}`) lets each later phase add one entry and one route folder.
  - Shared `useEventStream()` SSE hook, `usePlan()`, and an `<UpgradeGate feature>` component.
- Housekeeping: remove the stray `cli/tests/unit/cli/--path-format=absolute/` folder (it holds a `.git`) and fix the test git call whose arguments create it.
- **Tests:** entitlement matrix (each plan × gated operation); SSE resume and cross-replica fan-out (two replicas, as in the gateway tests); capability filtering in placement; Playwright smoke test (login → org → project) in `tests/e2e/web`.

**Phase 10 status: DONE.** What was built, what differs from the text above, and what a later phase must know:
- **Plans** (migration 00012, `internal/entitlements`): `plans(id, name, rank, limits jsonb)` seeded with `free`, `starter`, `pro`; `orgs.plan_id` defaults to `free`. `Checker` has `Require` (feature flags), `Limit` (counts, total after the change) and `InstanceType`; a refusal is a `*RequiredError` that the API turns into `402 plan_required` with `feature` and `required_plan` (the smallest plan that allows it). A failure to look the plan up is a 500, never a refusal-as-upsell or a free pass. `GET /orgs/{org}/plan` (viewer), `PUT` (platform admin only, not even the owner; audited, and on the timeline), `GET /plans`. `billing.Provider` has only `Manual`.
- **Build concurrency now comes from the plan** (`RunnerConfig.OrgLimit`; `CP_BUILD_ORG_CONCURRENCY` applies only where no resolver is wired, i.e. in tests). The seeded values are 2/3/5, so the free plan equals the old default. A lookup failure defers the build (River retries), it does not run unchecked.
- **Deviation: `max_services` is defined but not enforced yet.** Nothing creates services through the API (the pipeline does, from `transform.yaml`); Phase 11 adds the service lifecycle and enforces it there. `shell` and `disk_max_gb` are flags with no feature behind them until Phases 17 and 18. `compute.Catalog` and `CP_INSTANCE_TYPES` exist; the deployer does not use them until Phase 15.
- **Events** (migration 00013, `internal/events`): `service_events` with the tenant rule enforced by composite foreign keys (an event cannot point at another organization's project or service environment; a deleted target keeps the history and drops the pointer). `events.Record(ctx, q, Event)` is written in the same transaction as the change and refuses unregistered kinds, a missing organization or actor, and payloads over 4 KiB. Kinds today: `deploy.started|succeeded|failed|canceled|skipped`, `org.plan_changed`. A test keeps the registry equal to the OpenAPI `EventKind` enum. `deployment_events` and `audit_log` are kept; the deployer writes the timeline beside them at its existing transactional points (`internal/deploy/events.go`), and the deployment messages are the already-redacted ones.
- **Live stream:** `GET /orgs/{org}/events` with `Accept: text/event-stream`; the id is the event id, `Last-Event-ID` or `?after=` resumes, no cursor means "from now". The `Bus` carries wake-ups only (a trigger does `pg_notify`; one `LISTEN` per process); a stream reads the table from its cursor, polls every 5 s as a safety net, and ends after 2 h with an `end` event. **The bus listens on a connection of its own**: a borrowed pool connection made `Pool.Close` wait forever (found by the full run). `App.StartEvents/StopEvents` start it, and the test harness calls them like `StartJobs`.
- **Capabilities:** `hosts.capabilities` already existed (stored from Hello). Placement now takes `Need.Capabilities` and `Candidate.Capabilities` and says which one a host lacks. Nothing requires one yet.
- **Dashboard: built, then removed for now.** A first dashboard shell was built at `web/` (repository root; React, Vite, TanStack, a feature registry, plan gate and live events; embedded with `-tags webdist`) and then taken out again at the owner's request, to test through the `transform` CLI first. It is in git history at commit `780bc60` (`git show 780bc60 --stat`); restoring it means checking out `web/`, `control-plane/internal/web/` and `control-plane/tests/unit/web/` from that commit and re-adding the `mux.Handle("/", web.Handler(web.Assets()))` line in `internal/server/server.go`, the three Makefile targets and the README section (all in that commit's diff). It was never opened in a real browser: Playwright does not support this machine's OS (Ubuntu 20.04). **The API is what a dashboard needs and it stays**: plans, the timeline and its live stream, and the CLI-less endpoints are all unchanged.
- **Housekeeping:** a tracked file named `cli/tests/unit/cli/--path-format=absolute\n.git/transform-link.json` (a leftover of an older `git rev-parse` call) was removed, and `make check-layout` in `cli` and `control-plane` now fails on a tracked name that starts with `-` or contains a newline. The dashboard's tests live in `web/tests/`, not beside the code, and `make lint` enforces it.
- **Tests:** `tests/unit/{entitlements,compute,events,web}`, `tests/unit/deploy` (capabilities), `tests/unit/config` (instance types), `tests/integration/api/{plans,events}_test.go` (every role, tenant isolation, platform-admin-only changes, audit and timeline entries, paging without gaps, filters that cannot reach another organization, the live stream proving the notification path by arriving well inside the polling interval, resume by header and by `?after=`), `tests/integration/builds` (the organization's own limit overrides the platform setting; a failed lookup defers the build), `tests/integration/deploy/timeline_test.go` (a real deployment's outcomes on the timeline, a failure message that quotes a secret value leaves none behind, a cancel attributed to the person).

**Phase 10b status: DONE** (CLI for what Phase 10 built; the console is driven through `transform` while the dashboard is on hold).
- **Commands:** `plan` (`--all` compares plans), `plan set <plan>` (platform administrators), `events [service]` (`--env`, repeated `--kind`, `--since`, `--limit`, `--all-projects`, `-f`, `--json` as one event per line), `deployment <id>` (targets, the container's last output with terminal sequences stripped unless `--raw`, the deployment's own events), `cancel <id>`, `pushes` (each push with the decision and reason per service).
- **Ids:** the commands that take a deployment accept the prefix `transform deploys` prints (at least 4 characters, ambiguity and no-match are errors, never a guess) or a whole id, which needs no link and no listing.
- **Shared pieces** (for Phases 11-18): `apiclient.Events`, a server-sent-events reader that reconnects with `Last-Event-ID` and backoff, resumes from the server's `: open after N` comment when nothing arrived before a drop, retries 5xx/408/429 and network errors but ends on any other 4xx, and treats the server's `end` event as "reconnect"; plan refusals (`apiclient.Error.Feature/RequiredPlan`, and `fail` points to `transform plan --all`); `resolveDuration` (span, RFC 3339 or unix time) used by `events --since`; `Env.Context` so a followed command can be ended like Ctrl-C in tests.
- **Deviation: `confirm(prompt, --yes)` was not built here.** Nothing in 10b is destructive, so it lands with the first command that needs it (`delete` in Phase 11) instead of sitting unused.
- **Found by the real-binary test:** a timeline followed from before the first deployment printed service ids instead of names, because the names were read once at start. Names are now looked up again the first time an unknown service appears (unit and end-to-end tests).
- **Tests:** `cli/tests/unit/apiclient` (the stream reader: framing, reconnect and resume ids, announced start, retry rules, a page that is not a stream, plan-refusal fields); `cli/tests/unit/cli/console_test.go` (every command, filters sent to the server, paging to the cut-off, follow with a drop, JSON, usage and exit codes); `control-plane/tests/integration/deploy/cli_console_test.go` (the binary against a real control plane: owner refused and platform admin allowed to change a plan, `events -f` seeing a real deployment's timeline and the organization-only plan event, pushes, deployments, canceling a waiting and a running deployment, a viewer unable to cancel, an outsider seeing nothing). Mutation checks: starting the stream after the newest shown id, dropping the repeat guard, cleaning the container's output, the ambiguous-prefix rule, sending `Last-Event-ID`, ending on a 4xx, newest-last ordering and the `--since` cut-off each make a test fail.

**Phase 11a status: DONE** (settings and a start command; commit `f9e44cc`). Settings are text overrides layered on
`transform.yaml` per service environment (`service_env_settings`, `core/spec` registry). The resolver applies them and
keeps the file's service as `service_envs.base_spec`. A settings change on a deployed service inserts a push scoped to
that service and environment (`pushes.only_services/only_environment`) at the branch head, so a command change redeploys
without building. `run.command` reaches the agent as argv (`DeployContainer.command`, capability `command`; placement
requires it). Deviations: no `run.entrypoint`; the "spec changed" explanation ignores overrides (display only).

**Phase 11b status: DONE** (environments and lifecycle). Migration `00015_lifecycle.sql`: `environments.auto_deploy`,
`service_envs.suspended_at/deleted_at` (route notify trigger widened). `PATCH` environments renames, re-points the
branch, sets `auto_deploy` (webhook pushes to a held environment are ignored with a note; manual and settings pushes
are not held), and `DELETE` refuses while a live service runs there. `suspend/resume/delete/restore` share one
transaction shape (`lifecycleOp`): they cancel unfinished deployments, stop the container (`Deployer.StopRunning`,
after commit, queued while a host is away) and `resume/restore` plan the previous release again. The deployer ends
deployments "skipped" for suspended or deleted services; the resolver records a skip decision for a deleted service
still in the file; the edge answers 503 for a suspended one and 404 for a deleted one. CLI: `suspend`, `resume`,
`delete`, `restore`, `environments`, with the shared `confirm` helper (refuses without a terminal and without `--yes`).
Not built: `--delete-disk` / `keep_builds` (no disks until Phase 18). Left for 11c: `deploy --sha`, deploy hooks,
`max_services`.

**Phase 11c status: DONE** (manual deploy, deploy hooks, `max_services`). `POST .../deploy` takes `sha` (a full or
abbreviated commit id; `Provider.CommitOnBranch` asks GitHub's compare API whether it is in the branch's history:
404 `commit_not_found`, 422 `commit_not_on_branch`) and `services[]` (stored as `pushes.only_services`, so the other
services are not touched; unknown names are 422). One `startManualDeploy` serves the API and the hook endpoint.
Deploy hooks (`00016_deploy_hooks.sql`): `POST /hooks/deploy/{token}` with no other credential; the token is
`dh_` + 32 random bytes, only its SHA-256 is stored, it is shown once, never written to the audit log, a call is
refused (429) within 10 s of the last one (`TouchDeployHook` is one conditional update, so it holds across control
plane replicas), a revoked or unknown token is the same 404. Admins make and revoke (at most 20 per project),
developers list. `?sha=` and `?service=` work on the hook. `max_services` is checked in the resolver where a service
is first created (or comes back from orphaned): an over-limit service is not created, the others are, and the check
run says "not created: ... the starter plan has room". Deviation from the plan: it is not a stored decision, because
a decision needs a service row and a name nobody can deploy should not take one.

**Phase 11 status: DONE** (11a `f9e44cc`, 11b `d5e6487`, 11c `ed1a108`). Left out on purpose: `run.entrypoint`;
`--delete-disk` and `keep_builds` (no disks until Phase 18); a source-IP limiter for unknown hook tokens (they are 32
random bytes and cost one indexed lookup).

#### Phase 11: Settings, Deploys, Manual deploy
- **Layered settings:**
  - `core/spec/overrides.go`: an `Overrides` struct of pointer fields (`Build.{Dockerfile,Target,Args,Command,Output}`, `Run.{Command,Port,Health,Resources,InstanceType,Instances}`). Add `Merge`, and `Origin(path) → yaml|override|default` for the UI.
  - Migration `service_env_settings(service_env_id, overrides jsonb, version, updated_by)`.
  - `GET /service-envs/{id}/settings` returns `{effective, yaml, overrides, origins}`; `PATCH` validates through `spec.ValidateEffective` and returns line-free issues.
  - **Applying an edit:** a write enqueues a synthetic resolve of the environment at `last_deployed_sha` (reusing `pipeline.ResolvePush` with a `trigger=settings` push). `watch.Decide` then picks build, redeploy or skip on its own, so no new decision logic is needed.
  - Add `deployments.trigger 'settings'`.
- **Start command:**
  - Spec field `run.command` (string → `sh -c`, or an argv list) and `run.entrypoint`.
  - Proto `DeployContainer.command`/`entrypoint` (`repeated string`); the agent sets `Cmd` and `Entrypoint` in `docker::create_and_start` and advertises `command`.
  - The `release_key` includes them, through the runtime spec.
- **Build command:** for static services it is `build.command` (already exists). Container services build from a Dockerfile; the Settings page shows the Dockerfile path and target. Buildpacks are a later `build.Builder` implementation; this plan leaves the interface unchanged.
- **Branch tracking:** `PATCH/DELETE /projects/{id}/environments/{env}` (rename, change branch, delete; refused when the environment has running services unless `?force`). Add `environments.auto_deploy bool default true`: when it is off, the webhook still records the push, but `ResolvePush` stops at decisions marked `held`, and the UI offers to "deploy this push".
- **Health checks:** effective `run.health` is editable as an override.
- **Deletion options:**
  - Add `services.status` values `suspended` and `deleted`.
  - Suspend: the agent stops the containers (`StopContainer remove=false`), the edge returns 503, and ports are kept.
  - Resume: start again through a redeploy of the current release.
  - Delete:
    - stops and removes the containers on every target;
    - frees the ports;
    - deletes domains and the S3 site prefix;
    - with options `{delete_disk, keep_builds}`, retains disks 7 days unless `delete_disk` is set;
    - writes a `deleted` event.
  - A deleted service still listed in `transform.yaml` is skipped by `Decide` with the reason "deleted in dashboard" until it is restored or removed from the file. It is never resurrected silently.
- **Deploys page:** a list with build status, trigger, commit, duration, live progress over SSE, the deploy detail (events, log tail, decision "why"), and Redeploy, Rollback and Cancel actions (the APIs exist).
- **Manual deploy:**
  - `DeployProjectRequest` gains `sha` (it must be reachable from the environment's branch, checked in the mirror) and `services[]` (resolve only those; the rest are recorded as `skip: not selected`).
  - **Deploy hooks:** `POST /hooks/deploy/{token}` with no auth (an unguessable token, stored hashed, rate-limited, revocable), managed through `GET/POST/DELETE /service-envs/{id}/deploy-hooks`.
  - CLI: `deploy --sha`; `deploy-hooks list|create|revoke`.
- **Tests:**
  - Merge and origin table tests, and key stability: an override equal to the yaml value gives the same key.
  - A settings edit makes a redeploy without a build, and a build-field edit makes a build.
  - Auto-deploy off holds pushes.
  - Suspend, resume and delete with each option, against a fake agent and a real agent run.
  - A deleted-but-in-yaml service is skipped.
  - Commit pinning refuses an unreachable sha.
  - Deploy hook token handling, plus mutation checks on the token compare and reachability.

**Phase 12 status: DONE.** The agent watches Docker's event stream for managed containers (`host-agent/src/events.rs`) and sends
`AgentMessage.container_event` (kind `CRASHED`, `OOM`, `RESTARTED`, `UNHEALTHY`; capability `container_events`).
- *Telling a stop from a crash.* The classifier keeps per-container state: a `kill` that ends the process (anything but HUP/USR1/USR2/WINCH)
  marks the next `die` as a stop, so deploys, stop commands, removals and the held-aside `-PREV` container say nothing. An `oom` is reported
  once and its `die` is not also a crash. A `restart` or a `start` after an unexpected `die` is one `RESTARTED`; an operator's `stop` cancels
  the pending restart. A plain `docker kill` is read as an operator's stop and not reported.
- *Rate limits, twice.* The agent allows one report per app and kind per 5 s and counts the rest in `suppressed`. The gateway
  (`internal/agentgw/container_events.go`) allows one timeline event per service environment and kind per `CP_AGENT_EVENT_GAP`
  (default 30 s) and adds what it refused to `suppressed` in the payload.
- *Trust.* The agent is trusted to be its host and no further: the app name must be `s-` and 12 hex digits, and the service environment must
  hold a port on that host (`FindServiceEnvOnHost`), so one host cannot write another's timeline. Payloads are fixed sentences, the exit
  code, the first 12 characters of the container id and the count; nothing from the container's output reaches the timeline.
- *Not done on purpose.* Events are watched only while a control plane session is open and start from "now": a crash while disconnected is
  not replayed (the next Hello's drift check shows a container that is no longer running). No `gap` event is recorded on reconnect.
- CLI: no new command. `events` shows the four new kinds with the server's sentence (`events api --kind instance.crashed`).

#### Phase 12: Events (container lifecycle)
- **Agent** (`host-agent/src/events.rs`):
  - Subscribe to the Docker events stream filtered by `label=transform.managed=true` (`die`, `oom`, `restart`, `health_status`, `start`, `stop`).
  - Send unsolicited `AgentMessage.container_event {app, kind, exit_code, ts_unix_nanos, detail}` (new oneof variant).
  - Reconnect the Docker stream with backoff; advertise `container_events`.
  - Events seen while disconnected are not replayed. The next Hello and the metrics restart counts cover the gap; record a `gap` event on reconnect.
- **Control plane:** the gateway maps the app to its service env (`agentgw.AppName` inverse) and records `instance.crashed`, `instance.oom`, `instance.restarted` and `instance.unhealthy`. Repeated events are rate-limited per instance (for example, collapse into "restarted 12× in 5 min").
- **Event catalog for the timeline:**
  - deploy started, succeeded, failed and rolled back;
  - build started, succeeded and failed;
  - settings changed (keys only), env vars changed (names only);
  - scaled, suspended, resumed, deleted;
  - domain added or verified;
  - shell opened or closed;
  - disk attached or resized;
  - instance crashed, OOM or restarted.
- **UI:** an Events page with a filterable timeline, live updates, and links to the related deploy, log time range or metrics window.
- **Tests:** a real-Docker agent test where a container exits non-zero, gets OOM-killed under a small memory limit, and restarts. The fake agent drives the mapping and rate limiting.

**Phase 13 status: DONE.** Hosts ship what containers write; the control plane stores, searches and expires it; `transform logs` reads it.
- *Agent* (`host-agent/src/logship.rs`, capability `log_ship`, `AGENT_LOG_LINES_PER_SEC`, default 500, 0 = off): a scan every 2 s starts one
  shipper per running managed container. It follows `docker logs --timestamps` from a cursor kept per app in `state.json`
  (only moves forward, survives restarts), masks secrets line by line (`Redactor::for_lines`: a multi-line secret is also masked
  one of its lines at a time), masks **before** cutting a line to 4 KiB, and sends `LogBatch` with `try_send`. A full queue or the
  per-second cap costs lines, counted in `dropped`. A resumed shipper asks Docker from the cursor's whole second and skips what it already sent.
- *What to mask comes from the container.* Containers carry `transform.secret_keys` (names only); the shipper reads the values from the
  container's own environment. The first version used the deploy's saved record and leaked a secret in the window between the container
  starting and the deploy recording its secrets (found by the real-Docker test); a container without the label (an older agent) is not shipped until its record exists.
- *Control plane* (`internal/logstore`, migration `00017_runtime_logs.sql`): `runtime_logs` partitioned by UTC day with a `(service_env_id, ts, id)`
  index and a trigram index on `line`. Partitions are made on demand (under an advisory lock) and three days ahead by the janitor. No foreign keys:
  rows of a deleted organization are expired like any other. The gateway ingests with `COPY`, only for an app that is a service environment holding
  a port on that host, at most 2000 lines per batch and `CP_AGENT_LOG_LINES_PER_SEC` (default 3000) lines per host per second, lines over `MaxPast`
  (7 days) refused; what is dropped is said in the log itself as a `system` line. `Maintain` (every 15 min in the gateway janitor, one replica at a time)
  archives a day to `logs/<org>/runtime/<service env>/<date>.ndjson.gz` and deletes it only when every plan's retention has passed
  for that organization, and drops an empty partition. A failed archive deletes nothing.
- *API:* `GET .../service-envs/{id}/logs` gained `source`, `q`, `until`, `stream`, `instance`, `deployment_id`, `cursor`, `limit`. Hosts with `log_ship`
  (or any stored-only parameter) are answered from the store; others live from the host as before. Reads never go further back than the plan's
  `log_retention_days`. Without `follow` a page ends with `{"done":true,"next":CURSOR}` while more lines match; with `follow` the server pages through
  history and then polls every second by arrival id. `deployment_id` is the span in which that deployment was the newest of its service.
- *CLI:* `logs --since/--until` (span, RFC 3339 or unix), `--grep`, `--stream`, `--instance`, `--deploy`, `--live`; stored history is paged by cursor.
  A search or range with no `--tail` returns every match instead of the last 100. The program's stderr and the platform's notes go to the command's stderr.
- *Not done on purpose:* `source=build|deploy` on this endpoint (builds keep `--build`; deployments `transform deployment`); a per-line `deployment_id`
  (the agent's deploy label is a command id, so `--deploy` uses time spans); the instance column is always 0 until Phase 15; archived days are not
  readable through the API; follow polls instead of using the event bus; the log viewer (the dashboard is on hold).

#### Phase 13: Logs (history and search)
- **Agent** (`host-agent/src/logship.rs`):
  - For each managed running container, follow `docker logs` with timestamps from a cursor (last shipped timestamp per container in `state.json`, using the atomic write in `state.rs`).
  - Redact through the existing `redact::Redactor` and the secrets from `Agent::known_secrets`.
  - Batch every 64 KiB or 1 s as unsolicited `AgentMessage.log_batch {app, records[{stream, ts, data}], dropped}`.
  - Send with `try_send` (as metrics do) and count drops. Cap lines per second per app (default 500).
  - Start and stop shippers from container events (Phase 12) and from deploys. Advertise `log_ship`.
- **Control plane** (`internal/logstore`; interface `Store{Append, Query, Tail, Archive}`):
  - `runtime_logs`, partitioned by day: `org_id`, `service_env_id`, `deployment_id`, `instance`, `stream`, `ts`, `line` (4 KiB cap, as for build logs). Index on `(service_env_id, ts)`, plus a GIN `pg_trgm` index on `line`.
  - The janitor creates partitions ahead of time, archives partitions past the plan's `log_retention_days` to `logs/<org>/runtime/<service_env>/<date>.ndjson.gz` (reusing `internal/blob`), then drops them.
  - Gateway ingestion is bounded per host and per message.
- **API:** `GET /service-envs/{id}/logs?source=runtime|build|deploy&q=&since=&until=&instance=&stream=&cursor=&follow=`.
  - `runtime` reads history from the store; `follow` serves live data from `Bus` notifications of new rows, falling back to today's live agent path when the host lacks `log_ship`.
  - `build` delegates to the existing build log store; `deploy` returns deployment events and health tails.
  - Search is substring (trigram) for now; the response says `search: substring`, so a regex or Loki backend can be added later without changing the API.
- **UI:** a log viewer with a virtualized list, live tail, search, time range, instance and stream filters, a download of the range, and ANSI rendering. Strip control sequences, as the CLI does.
- CLI: `logs --since/--until/--grep`, which works on stored history.
- **Tests:**
  - Shipper cursor resume after an agent restart (no duplicates, no gap); redaction across batch boundaries; drop accounting.
  - Partition rotation and archive; search; retention per plan.
  - Cross-org isolation of queries.
  - An end-to-end run with the real agent: a busybox container echoes a secret, the stored lines are masked, and the search finds them.

**Phase 14 status: DONE.** What a service uses and serves is stored at three resolutions, read as named series, and shown by `transform metrics`.
- *Resources:* the agent reports `mem_limit` with each container (additive proto field). The gateway stores a sample per service environment at its
  existing 5 s per host rate, only for apps that hold a port on the reporting host (`ListHostServiceEnvs`), into `service_metrics`.
- *Requests:* the router counts per service (status class, 11 latency buckets, bytes) in memory and reports every `CP_EDGE_METRICS_FLUSH` (10 s) to
  `POST /internal/edge/metrics` on the api role, with a shared bearer token (`CP_EDGE_INGEST_TOKEN`; constant-time compare; the route does not exist
  without it). A failed report is kept for the next one (bounded), a redirect is never followed with the token. The endpoint believes the router only that far: the
  service environment must exist, its organization comes from the database, the time is the control plane's, counts are clamped. The router stays a plain
  reader of the main schema; nothing else was given write access.
- *Storage and rollups* (`internal/metricstore`, migration `00018_metrics.sql`): one table per kind with a `res` column (0 as measured, 60, 3600); the gateway's
  janitor (one replica at a time, every minute) rolls whole minutes and hours up (idempotently, over the last 3 h), keeps raw for 24 h and minutes for 7 d, and
  expires hours per organization by `metrics_retention_days`. Latency buckets are summed with a small SQL aggregate (`sum_bigint_array`).
  A first version of the per-organization expiry forgot `res = 3600` and deleted minute points of short plans: found by the rollup test.
- *API:* `GET .../service-envs/{id}/metrics?series&from&to&step&instance`, series `cpu memory memory_limit network_rx network_tx restarts requests status_2xx..5xx
  latency_p50/p95/p99` (a test keeps the list equal to the OpenAPI enum). Rates come from counter differences (a counter that went down is a container that started
  over), instances are summed unless one is asked for, missing data is `null`, the step is raised to what the data has and to at most 1000 points, the newest
  (unfinished) step is included, and nothing older than the plan keeps is served.
- *CLI:* `transform metrics <service> [--since --until --series --instance --step --width --watch --every --json]`: a row per series with now, average, peak and a
  sparkline of the window; gaps stay gaps.
- *Not done on purpose:* per-instance series in one answer (an `instance` filter only; Phase 15 gives instances), event markers on charts and the dashboard, request
  telemetry for hosts behind more than one router flush interval of clock skew (the control plane's clock is used), percentiles beyond what the 11 buckets resolve.

#### Phase 14: Metrics (resources and requests)
- **Ingestion:** when gateway metrics arrive, map containers to service envs and write `service_metrics(service_env_id, instance, ts, cpu_pct, mem_bytes, mem_limit, net_rx, net_tx, restarts)` at the existing 5 s per host limit. Send `mem_limit` from the agent: add it to `ContainerMetrics`, additively.
- **Request telemetry:**
  - The edge `handler` aggregates per route and upstream in memory (count by status class, bytes in and out, latency into fixed log buckets matching `edge_request_seconds`).
  - Every 10 s it flushes to `request_metrics(service_env_id, ts, counts jsonb, latency_buckets int[], bytes_in, bytes_out)`. The edge role gets a narrow write path: a `metrics_writer` database role, or a small authenticated ingest endpoint on the api role. Prefer the ingest endpoint, so the edge stays read-only on the main schema.
- **Rollups** (`internal/metricstore`): raw for 24 h, 1-minute rollups for 7 days, 1-hour rollups up to the plan's `metrics_retention_days`. The janitor computes them. Percentiles come from the bucket arrays.
- **API:** `GET /service-envs/{id}/metrics?series=cpu,memory,network,restarts,requests,status,latency_p50,latency_p95,latency_p99&from=&to=&step=&instance=` returns a `{series:[{name, unit, points}]}` shape that is easy to extend. Adding a metric means adding a series name.
- **UI:** charts (follow the `dataviz` skill when building them) for CPU and memory against the limit, network, requests by status, and latency percentiles, with per-instance breakdown and event markers on the time axis.
- **Tests:** rollup correctness (property test: rollup of raw data equals a direct aggregate); percentile from buckets; edge counter flush under concurrency; retention per plan; the series list stays in step between the API enum and the store.

**Phase 15 status: DONE.** A container service can run several instances, in a size from the catalog, changed with `transform scale`, `transform size` and read with `transform instances`.
- *Spec and settings* (`core/spec`): `run.instances` (1 to 100) and `run.instance_type`, in `transform.yaml` and as settings overrides. Left unset or at 1 they leave the
  canonical runtime spec byte for byte as it was. `run.instance_type` is part of the release; **`run.instances` is not** (`watch.ReleaseKeyJSON` ignores it), so
  scaling never restarts what runs. `watch.Decide` compares the deployed count (`service_envs.deployed_instances`) and answers "redeploy: the number of instances
  changed from 1 to 3" for an equal release key; the deployment is created with the new trigger `scale`.
- *Sizes and plans* (`compute.Catalog.Check`): checked where a person sets it (the settings API: 402 `plan_required` naming the plan that allows it, 422 for a size
  that does not exist or explicit limits that do not fit the size) and where a push resolves (an over-plan file is a decision `error: not deployed: ...`, what runs is
  left alone). Explicit `run.resources` win over the size and must fit within it; a service with no size behaves as before (default reservation, limits only if set).
  At deploy time `Deployer.sized` fills CPU and memory from the catalog; placement reserves what the size says.
- *One app per instance:* instance 0 keeps the name containers always had (`s-<12 hex>`), instance N is `s-<12 hex>-N` (`agentgw.InstanceApp` / `ParseApp`). The agent
  and proto did not change. `deployment_targets` has a row per instance (`instance`, `kept`, `draining_at`), `port_allocations` a row per (host, service env,
  instance). Gateway ingestion (metrics, stored logs, container events, drift) maps an app to its instance and still only believes a host about instances it holds.
- *Placement* (`deploy.PlaceInstances`): an instance stays on its host while that qualifies (same port, replaced in place); new ones are spread (a host that already has
  one of the service's instances goes behind every host that has none), and a host's room is used up as instances are placed. Two instances share a host only when
  nothing else can take them, and the deployment's history says so. With one instance it is exactly the old `Place`. Port locks are taken per host in one order.
- *Rolling deploys* (`deploy.await`): instances are replaced one at a time, in order. Before replacing an instance in place the deployer sets `draining_at` on its
  live target (a NOTIFY makes the router drop it), waits `CP_DEPLOY_DRAIN_DELAY` (2 s), sends the command, and puts it back when the host reports success or failure.
  A service with one instance is replaced as before (no drain: there is nothing to take its traffic). If instance k fails the deployment stops: the host already rolled
  k back, the later ones are marked `canceled: not attempted` and keep the old release, **the earlier ones already run the new release** (the message says so), and
  `current_deployment_id` does not move. A crash mid-rollout resumes at the instance the records say is next; the janitor puts back an instance left draining with no
  rollout in progress. Rollbacks and manual deploys change the release, not the number of instances.
- *Scale* is a deployment with the same release: existing instances are recorded as `kept` targets (no command), new ones are placed and deployed, and removed ones
  (highest numbers first) have their port released and their container stopped after the router stopped sending to them (`CP_DEPLOY_DRAIN_DELAY`).
- *Router:* a route has several upstreams, taken round-robin with the existing per-upstream breaker; a request that cannot reach an instance and has no body is sent to
  the next one. Requests with a body are not sent twice. Instances being replaced are not routed.
- *API:* `GET /service-envs/{id}/instances` (size, deployed and desired counts, deployment in progress, and per instance host, port, state, uptime, restarts, CPU,
  memory); deployment targets say their instance and whether they were kept. State is what the host last said (its list at connect and its readings every few seconds):
  running, draining, stopped, unknown or host_offline. Changing the number or size is the existing settings API.
- *CLI:* `transform instances`, `transform scale <service> <n>` (follows the change like `settings`), `transform size <service> [type]`; `transform deployment` shows
  each instance of a deployment.
- *Not done on purpose:* autoscaling (the scale path above is what it would call), dashboard UI, live (non-stored) log reads of an instance other than 0 (stored logs
  carry the instance and `--instance` filters them), running a service on several hosts of one overlay network (no private addressing between hosts), moving a rollout
  past a failed instance automatically.

#### Phase 15: Compute and manual replicas
- **Instance size:** `run.instance_type` (spec and override). Resources come from the catalog. An explicit `run.resources` must fit within the type. Entitlement checks apply to the type. Placement reservations use the type.
- **Replicas:** `run.instances` (default 1, at most the plan's `max_instances`).
  - Each instance is its **own agent app** `s-<12 hex>-<i>` (`agentgw.AppName(serviceEnv, i)`; it passes `validate_app`). The agent needs **no change**: its per-app swap, health gate and rollback stay as they are.
  - `deployment_targets` already has one row per host. Make it one row per instance, with an `instance` column and its own port allocation.
  - `place.Place` returns N placements: spread across hosts (soft anti-affinity), sticky per instance index, and N on one host allowed only when no other host fits (recorded in the event).
  - The **`deploy.Strategy` interface** has a `Rolling{maxUnavailable: 1}` implementation that updates one instance at a time. Before each swap it marks the target `draining`, which removes it from the edge route through NOTIFY, and re-adds it after the health check passes. If an instance fails, the strategy stops; the agent has already rolled that instance back, so the remaining ones keep serving the old release and the deployment is marked `failed` with the instance noted. N=1 behaves exactly like today.
  - **Scale** without a release change: `PATCH settings {instances}` → a `scale` deployment that adds instances (deploys the current release to new targets) or removes the highest indexes (drain, then `StopContainer remove`). Add `deployments.trigger 'scale'`.
- **Edge:** a route holds `[]upstream`. Use round-robin with the existing per-upstream breaker, and skip `draining` upstreams. Keep it simple: no sticky sessions.
- **Autoscaling** (designed, not built): `run.autoscale {min,max,target_cpu,target_memory}` would be read by a future `jobs.Autoscale` from `metricstore`. The Strategy and scale path above is what it would call.
- **UI (Compute):** instance type picker (with plan gating and an upgrade prompt), instance count, and a per-instance list (host, state, uptime, restarts).
- **Tests:**
  - Placement for N (spread, fallback, capacity).
  - Rolling update with one instance failing; no request failures during a rollout with N=2: a load loop through the edge sees no 5xx and no connection errors.
  - Scale up and down; port accounting; the plan limit.
  - A real-agent end-to-end test with 2 instances on one host.

**Phase 16 status: DONE.** A whole `.env` file goes in as one change, and `transform connect` says how to reach a service.
- *Batch env:* the plan's `PUT .../env:batch` was not added. `PATCH .../env` already set and removed variables in one transaction with one `env_version` bump and one
  redeploy (`planEnvChange`), so a second endpoint would have been the same thing under another name. What changed: a request may hold 200 variables (it was 100), so a
  file at the service's limit (200) fits one request, and the total stays checked under the same row lock (`too_many_variables`, nothing changes). `EnvState` gained
  `deployed_version`: the `env_version` of the live deployment, so a client can show "the running service has older values" without guessing. It is null until a
  deployment succeeded.
- *Connect:* `GET /service-envs/{id}/connect` (viewer): service, environment, type, whether it is deployed, its address (the platform name, else the first verified
  domain; none for an installation without `CP_EDGE_DOMAIN`), the port and protocol it listens on (from the live deployment's spec; http is the only protocol today), its
  domains with the DNS records still to create for unverified ones, the environment's deploy hooks and the shape of a hook's address, and commands to copy (`curl`,
  `transform logs`, `transform deploy`, and `transform domains verify` for each name still waiting). Hooks are shown to developers and above only. A hook's token is not
  in the response: it is shown once, when the hook is created.
- *CLI:* `transform env import <service> FILE|-` reads a `.env` file (`dotenv.go`: `export`, comments, "double" and 'single' quotes, multi-line quoted values, escapes,
  `KEY=` for empty, a repeated key takes the last value and warns, nothing is expanded; the first error stops it with its line). It compares with the service's
  variables and prints added (+), changed (~), removed (-, only with `--prune`), and unchanged counts, and asks before applying (`--yes` for scripts and standard input,
  `--dry-run` to only look). Only what changed is sent. A variable that already is a secret stays one (its value cannot be compared, so it is written again); `--secret KEY`
  makes another one. A name that looks like a secret (`TOKEN`, `PASSWORD`, `API_KEY`...) is stored in the open unless marked, so the diff hides its value and says to
  mark it. Platform names (`PORT`, `TRANSFORM_*`), a file over 1 MiB and a total over 200 are refused before the server is asked. `transform env list` says when the
  running service has older values. `transform connect <service>` prints the connect payload.
- *Internal service-to-service addresses are not offered.* Design note for the follow-up: the org bridge networks are per host, so `http://other-service:PORT` would work
  only when two services happen to share a host, and a name that works by accident is worse than none. Two ways to do it: **(a)** a WireGuard mesh between hosts, each
  host given a /24 from a private range, org bridges routed through it, and a per-org name served by a resolver on each host (`<service>.<org>.internal`), with the
  firewall allowing a bridge only to its own org's range; the cost is key distribution and an agent that manages interfaces. **(b)** an internal edge listener on each
  host that routes `<service>.<org>.internal` through the existing router, authenticated with a per-service token the platform injects as `TRANSFORM_INTERNAL_TOKEN`; it
  reuses the router, balancing and draining of Phase 15 and needs no network changes, but every call takes a hop through the router and the services must send the
  token. Recommended: (b) first, since it reuses what exists and can be switched on per org; (a) when raw TCP between services is needed.

#### Phase 16: Environment and Connect
- **Environment UI:** an editor over the existing env API with masked secret values (write-only), bulk paste of a `.env` file (parsed client-side, reviewed as a diff before saving, then written by a new `PUT .../env:batch` so it is one version bump and one redeploy), and a "redeploy needed" banner showing the `env_version` drift.
- **Connect:** `GET /service-envs/{id}/connect` returns:
  - the platform URL and custom domains with verification state and DNS records to create;
  - the port and protocol;
  - deploy hook management (Phase 11);
  - copyable `curl`, `transform logs` and `transform deploy` snippets.
- **Internal service-to-service addresses:** per-host org bridges cannot cross hosts, so these are **not offered yet**. Supporting them needs a private overlay (WireGuard mesh, or an internal edge listener with service tokens). Write it up as a follow-up design note in `PLAN.md`; don't show a URL that only works by accident of co-location.
- **Tests:** batch env versioning (one redeploy); the connect payload per role; DNS instructions for an unverified domain.

**Phase 17 status: DONE.** `transform shell` opens a shell, or runs one command, in a running instance of a service.
- *Proto* (additive): `ExecStart{app, command[], tty, cols, rows}`, `ExecInput{target_request_id, data, eof}`, `ExecResize`, `ExecOutput{stream, data}`,
  `CommandResult.exec = ExecResult{exit_code}` and the error code `TIMED_OUT`. Capability `exec`.
- *Agent* (`host-agent/src/exec.rs`): bollard `create_exec` and `start_exec` on a **running container this agent manages** (an unmanaged one is refused
  with the same rule as every other command; a stopped one is `INVALID_ARGUMENT`). It runs unprivileged, as the container's user, under the container's limits. Limits: 30 min
  idle (no input and no output), 2 h in all, 4 per app, output held to about 1 MiB a second (the container's own writes wait), all but the first configurable
  (`AGENT_EXEC_IDLE_SECS`, `AGENT_EXEC_MAX_SECS`, `AGENT_EXEC=false` removes the capability). Cancel, a timeout and the session ending kill the command:
  closing a terminal hangs it up, and for one without a terminal the agent finds the process's id inside the container (`NSpid`) and runs `kill -KILL` there.
  The dispatcher's only change is `inputs`, a map from request id to the running exec's input channel, which any later streaming-input command can use; an exec
  whose input queue overflows is ended rather than buffered without limit. For a terminal, the end of input is Ctrl-D (closing the connection's write side would also end what
  the terminal prints: a test found that). Nothing the command reads or writes is stored, logged or redacted.
- *Gateway:* `OpenExec` is live like `OpenLogs` (not the outbox): `ExecSession{C, Input, Resize, Close}`, at most 64 per host, a reader that cannot keep up loses
  the session and the command is killed, never output dropped from the middle of it. A host held by another replica is reached through the peer API
  (`/internal/v1/exec` streams output as JSON lines; input and resizes are small separate requests that name the session, one at a time and in order).
- *API:* `POST .../shell-tickets` (developer; `shell` entitlement: 402 names the plan that has it) and `GET .../shell?ticket=`, a WebSocket (`github.com/coder/websocket`).
  A ticket is random, stored as a hash, valid 30 s, spent by the first connection that presents it (even a refused one), and bound to the credential that asked
  (session, API key, or the bearer token): another login of the same person cannot use it. The connection is authenticated like any API call **and** needs the
  ticket; the role, plan, host and capability are checked again at the door; a browser's `Origin` must be the installation's. The first message the client
  sends is `start{command, tty, cols, rows}`, so what a person types as a command never appears in a URL. Binary frames are input (client to server) and output with a stream byte (server to
  client). Opening and closing are events (`shell.opened`, `shell.closed`) and audit entries (`shell.open`, `shell.close`) with actor, instance, seconds, how it ended and the exit
  status. Tests scan every table and the captured log for what was typed and printed, and for the ticket.
- *CLI:* `transform shell <service> [--env] [--instance N] [-t|-T] [-- command...]`. With a terminal on both ends it uses one (raw mode, resizes follow the window, `~.` at the start of
  a line disconnects, as in ssh); otherwise it pipes standard input and output, sends standard error to standard error and exits with the command's own status (130 when
  interrupted, which also kills the command). The ticket is never printed. `transform events` describes the shell events.
- *Decisions to know about:* (1) A shell can read the container's environment, so a **developer can read secret values** that the API never returns; the plan said developer, and that is what is
  enforced. **Decided: developers keep it** (confirmed when Phase 17 was reviewed). Raising it to admin later is one constant (`auth.RoleDeveloper` in `handlers_shell.go`). (2) The agent does not redact shell output (it would hold back bytes and break
  interactive use). (3) Only the instance's own container is reachable: no host shell. (4) Docker answers a program that does not exist with status 127, which is what the command returns.
- *Not done:* the dashboard's terminal (xterm.js), a Windows raw-mode resize (the size is read once there), recording or replaying sessions (on purpose).

#### Phase 17: Shell
- **Proto** (additive):
  - `ControlMessage`: `ExecStart{app, command[], tty, cols, rows}`, `ExecInput{target_request_id, data, eof}`, `ExecResize{target_request_id, cols, rows}`.
  - `AgentMessage`: `ExecOutput{data, stream}`, and `CommandResult.detail = ExecResult{exit_code}`.
- **Agent** (`host-agent/src/exec.rs`):
  - bollard `create_exec` / `start_exec` (attached, with a tty) on a managed container only.
  - `Dispatcher` gains an `inputs: Mutex<HashMap<request_id, mpsc::Sender<ExecIn>>>`, so `ExecInput` and `ExecResize` route to the running exec. This is the only dispatcher change, and it is generic for any future streaming-input command.
  - Limits: 30 min idle, 2 h maximum, 4 concurrent per app; output above 1 MiB/s is throttled. Cancel kills the exec.
  - Output is **not stored or logged**.
  - Advertise `exec`.
- **Control plane:**
  - The gateway's `OpenExec` is live like `OpenLogs` (not the outbox) and proxied across replicas through the existing peer API.
  - Endpoint flow: `POST /service-envs/{id}/shell-tickets` (developer role, entitlement `shell`, CSRF-protected) returns a one-time ticket valid for 30 s. `GET /service-envs/{id}/shell?ticket=&instance=` then upgrades to a WebSocket, checks the Origin and binds the ticket to the user and session.
  - Audit and events: opened and closed, with actor, instance and duration. Never the content.
- **CLI:** `transform shell <service> [--instance] [-- cmd]` (raw terminal mode). **UI:** xterm.js in the Shell page, with an upgrade gate.
- **Tests:**
  - Real Docker: an interactive session (`echo`, exit code), resize, idle timeout, cancel, refusal on an unmanaged container.
  - Ticket single use, expiry and binding; the role and plan matrix; a replica hop; output never reaching logs (scan captured slog).

**Phase 18 status: DONE (soft limit only).** `transform disk` attaches, resizes, shows and detaches a persistent disk.
- *Spec and settings:* `run.disk {mount_path, size}` (also the settings `run.disk.mount_path` and `run.disk.size`, which are set together). Containers only; an absolute, simple
  path (`[A-Za-z0-9_./-]`, not `/`, `/proc`, `/sys`, `/dev` or under them); a size of 1Gi to 16Ti; **`instances` above 1 is an error**. The whole disk is part of the runtime spec, so it is
  part of the release key: attaching, moving or resizing a disk is a redeploy without a rebuild (the same path as any other run setting). The plan: the `disk` feature (a plan with `disk_max_gb` of 0 has none)
  and `disk_max_gb` as the cap **per disk**, rounded up to whole GiB (`compute.Check`, which the settings handler and the pipeline already call, so a disk the plan does not allow is 402 on a
  settings edit and "not deployed: ..." on a push).
- *Proto* (additive): `DeployContainer.volumes [VolumeMount{name, mount_path, size_bytes}]`, `ContainerMetrics.volumes [VolumeUsage{name, used_bytes}]`, and the command `RemoveVolume{name}` (a new `oneof` variant). Capability `volumes`;
  placement requires it for a service with a disk, so an older agent is never given one (it would start the container with the disk missing and the data going nowhere).
- *Agent* (`host-agent/src/volume.rs`, `VolumeDriver` trait with `ensure`, `usage`, `remove`): `LocalDriver`, a Docker named volume `transform-vol-<32 hex>` carrying the managed label. `ensure` runs **before** the old container is stopped, so a volume
  that cannot be had (the name belongs to something that is not ours) fails the deploy with the old release still serving. The deploy swap and its rollback are unchanged: the volume is not part of
  a container, so the rolled-back container mounts the same data. `usage` walks the volume's directory (blocks, not sizes) and falls back to `du` inside the container when the agent cannot read Docker's directory, cached 10 s.
  `RemoveVolume` is the only way a volume is ever removed: idempotent, refused for a volume that is not ours and for one a container still mounts (never forced). The mount checks are `isolation::volumes`.
- *Control plane:* table `volumes` (one live row per service environment; `status` active/removing/removed, `delete_after`, `warn_level`). **Pinned placement:** once a release has run (or the volume has been measured) the data is on its host and
  `Deployer.place` considers that host only. If it is offline the deployment waits (the existing queue timeout applies, then it fails), says "its disk lives on host X and cannot move to another", and the service gets one `disk.host_unavailable` event.
  Detaching (a release without the disk) gives the volume a `delete_after` of now plus **`CP_DISK_RETENTION`** (default 7 days); attaching again within it reuses the same volume and clears that; deleting a service does the same and restoring it clears it.
  `DELETE .../disk` (admin) deletes the data now, only when the service is not configured to have a disk. The gateway janitor (every tick, one cheap indexed query) sends `RemoveVolume` for volumes past `delete_after`, marks them removed when the command
  succeeds (event `disk.removed`) and tries again in 10 minutes when it did not (a container may still be stopping). Growing is a settings edit; shrinking is 422 on the edit and a failed deployment if a stored spec asks for it.
  Usage comes in with the metrics (one report per host per 5 s): `used_bytes`, and the events `disk.nearly_full` at 80% and `disk.full` at 100%, each announced once; a level falls only below 75% and 95%.
- *API:* `GET .../service-envs/{id}/disk` (viewer): attached, origin (`transform.yaml` or `override`), mount path, size, used, host, status, `delete_after`, warning, driver `local`, limit `soft`.
- *CLI:* `disk api`, `disk attach api /data 10Gi`, `disk resize api 20Gi`, `disk detach api [--delete] [--yes]` (a disk declared in `transform.yaml` is detached by editing the file); the new events are described.
- **Not built, on purpose:** the `XfsQuotaDriver` and the `disk_quota` capability. A hard limit needs a filesystem that enforces project quotas under Docker's volume directory, and this host cannot show that it works, so the limit is
  **soft** everywhere: usage is measured and warned about, and a container can fill the host's disk (the host's own disk metric still shows it). The trait is where a quota driver goes; `DiskState.limit` already says `soft` or `hard`.
  **Snapshots** (the stretch goal) are not built.
- *Known limits:* a fresh volume is owned by root (Docker copies the ownership of an existing directory at the mount path on first use, so a service whose image creates `/data` for its user gets it right); a rollback to a release that
  had no disk runs without it and retains the volume, as detaching does; sharing a disk between services and moving data to another host are not supported.
- *Tests take longer:* the deploy integration package now needs about 11 minutes, past Go's default 10-minute test timeout, so `make test-docker` passes `-timeout 30m` (run it by hand with `-timeout`).
- *Tests:* agent, real Docker (`host-agent/tests/volumes.rs`): data survives a redeploy, a stop that removes the container, a failed deploy that rolls back, and an agent restart; usage reaches the metrics; removal only on request, never for a volume in use
  or not ours; a volume we cannot have leaves the running container alone; the mount rules. Control plane: the plan matrix and limits, pinned placement with the host away and back, an old agent not used, grow and refused shrink, retention and re-attach and the
  janitor's removal with a retry, delete now, service delete and restore, usage and warnings, the level function; real agent end to end through the CLI (attach, write a file through `transform shell`, redeploy, read it back, detach, attach, delete).

#### Phase 18: Disk (persistent volumes)
- **Spec and settings:** `run.disk {mount_path, size: 10Gi}`, sized by the plan's `disk_max_gb`. A disk **forces `instances=1`** (validated) and makes placement **pinned** to the volume's host: no moves, so if that host is offline the service is down, and an event says so.
- **Proto:** `DeployContainer.volumes [{name, mount_path, size_bytes}]`, plus `ContainerMetrics.volumes [{name, used_bytes}]`, both additive.
- **Agent** (`host-agent/src/volume.rs`), using the `VolumeDriver` trait (`ensure`, `usage`, `remove`):
  - `XfsQuotaDriver`: hard limit through Docker's `--storage-opt size` on volumes, where the Docker root is xfs with `pquota`. It is detected at startup and advertised as the `disk_quota` capability.
  - `LocalDriver` (any host): Docker named volume `transform-vol-<id>`, usage measured and reported, soft limit enforced by the control plane with warnings at 80% and 100%.
  - Plans can require `disk_quota` hosts. Volumes carry the managed label, and the agent never removes one unless it receives an explicit `RemoveVolume` command, which is a new oneof variant.
  - The swap during deploy keeps the volume: the `-PREV` container and the new one mount the same volume one after the other, because the old one is stopped first, as today.
- **Control plane:** a `volumes(service_env_id, host_id, name, size_bytes, status, delete_after)` table. Delete with retention (Phase 11 deletion options); the janitor sends `RemoveVolume` after `delete_after`. Resizing up is allowed; resizing down is refused.
- **Snapshots** (stretch, behind the same trait): `SnapshotVolume` streams a tar to S3 through a presigned URL; daily on paid plans.
- **UI (Disk):** attach or resize/detach, usage chart (from metrics), retention notice, upgrade gate.
- **Tests:**
  - Real Docker: data survives a redeploy, a failed deploy with rollback, and an agent restart.
  - The `LocalDriver` usage report; the quota driver is skipped when xfs is unavailable.
  - Pinned placement with the host offline; delete with retention; refusal of a disk with `instances>1`.

**Phase 19 status: DONE (microVM builders and a shared rate limiter not built).** Phase 19 is hardening and operations. It adds no feature a user sees, except
that a request can now be refused with 429 and that `transform plan` shows two more limits.
- *Rate limits* (`internal/ratelimit`, `internal/api/ratelimit.go`, settings in `internal/config/limits.go`): a token bucket per key with bounded memory (idle buckets are swept; a flood of distinct keys evicts
  an arbitrary one). Four classes: `anon` (sign-in, registry token, deploy hooks, CLI config; per client address), `api` (every authenticated request; per user), `heavy` (deploys, imports, shell tickets, settings,
  domains, hooks, org and member creation; per user, on top of `api`) and `auth_fail` (requests with bad credentials; per address: past the limit an address is refused **before** its credentials are looked at, so guessing
  is slow and a good token from a bad address waits too). A refusal is 429 `rate_limited` with `Retry-After` and counted in `cp_rate_limited_total{class}`. The client address is the connection's, and `X-Forwarded-For`
  is believed only from `CP_TRUSTED_PROXIES`, and then read from the right. Each class is tunable or off (`CP_RATE_*_PER_MIN=0`); the test app turns them off and the rate-limit tests turn them back on.
- *Quotas beyond entitlements:* two new plan limits (migration `00022`): **`builds_per_day`** (free 50, starter 300, pro 2000; counted over the last 24 hours when a build would be *new*, so joining a queued build is free; a
  refused build is a decision of outcome `error` saying so, and the next push tries again) and **`max_domains`** (free 10, starter 50, pro 200; the whole organization's custom domains, because certificate authorities rate-limit
  issuance; refused with 402 naming the plan). `CP_MAX_OWNED_ORGS` and `CP_MAX_DEPLOY_HOOKS` replace two constants.
- *Queue gauges* (`internal/opsmetrics`): `cp_builds`, `cp_deployments`, `cp_hosts`, `cp_agent_commands_open`, `cp_jobs{queue,state}`, `cp_jobs_discarded_last_hour`, the age of the oldest queued build, pending deployment and open agent
  command, `cp_db_pool_*` and `cp_ops_metrics_up`, from a few aggregate queries cached for 10 s. Request counters say how much work was done; these say whether it is getting done.
- *Observability* (`deploy/observability/`): Prometheus scrape config, **18 alert rules** with their own `promtool` tests (including the healthy case and a new installation with no hosts), a Grafana dashboard (33 panels) with provisioning, and a
  compose profile that starts both. Loaded for real into Prometheus and Grafana while building this. Tests: every metric the alerts and dashboard read must be declared in the code, and every alert needs a runbook section named after it.
- *Backups* (`deploy/backup/`): `backup.sh` (custom-format dump, read back with `pg_restore --list`, checksum, private directory and files, old dumps pruned by name only, optional upload command), `restore-check.sh` (restore the newest
  dump into a scratch database, verify checksum and schema version, print row counts, always drop the scratch database), `restore.sh` (into an **empty** database only). Tested in a container against a real PostgreSQL, including a changed
  file, a truncated one, a dump older than expected, and files that must not be pruned.
- *Documents* (`docs/`): `threat-model.md` (assets, actors, trust boundaries, one section per feature that crosses one, including **shell, deploy hooks, log ingestion and the edge metrics path**, known gaps and what closes each) and
  `runbook.md` (roles, first install, **what a backup must also contain**, restore, release, key rotation, limits, a section per alert, incident procedures). A test checks that every `CP_*` setting named in them is read by the code.
- *Found and fixed on the way:* `deploy/compose.dev.yaml` had been committed corrupted in Phase 5 (a block duplicated and cut in half), so `make dev` could not have worked; it is repaired and validated with `docker compose config`.
- *Not built, on purpose:* **microVM builders** (a Firecracker-style `build.Builder`): it is a project of its own (a guest kernel and image pipeline, KVM on builder hosts, a vsock protocol) and cannot be shown working here; the threat model says what
  the Docker builder leaves open and to run workers on dedicated machines. A **shared rate limiter**: limits are per process, so N api replicas allow N times the rate (`Limiter` is the seam). **Per-tenant limits at the edge**,
  **audit and event retention**, an **organization suspension** state and **per-edge ingest credentials** are listed in the threat model's gaps table.
- *Tests:* `tests/unit/{ratelimit,api,config,observability,docs,entitlements}`; `tests/integration/api` (rate limits per class, forged and trusted `X-Forwarded-For`, failed-auth lockout before credentials are read, configurable caps, queue gauges against a real
  database); `tests/integration/deploy/quotas_test.go`; `tests/integration/observability` (`promtool check` and `promtool test` in a container); `tests/integration/backup`. 24 mutation checks on the new rules, all caught: bucket spending, refill, `Blocked`, sweep, key cap,
  address trust and which end of the chain, each class's coverage, the failure count and the order of the lockout, the heavy list, per-user keys, the org cap, the build quota and its 24-hour window, the domain limit, an alert threshold and clause,
  pruning by name, private directories, the empty-target rule, checksum and schema checks, and a gauge's source table. (Two first attempts were not real tests: one mutated a `.sql` file without regenerating, one changed `max` for `sum` where they are equal; both were redone.)

#### Phase 19: Hardening and ops (the old Phase 11, unchanged)
Quotas beyond entitlements, rate limits, backups, Grafana, the threat model (add sections for shell, deploy hooks, log ingestion and the edge metrics path), runbook, microVM builders.

#### Phase 20: Shared rate limiter (closes a Phase 19 gap)
**Phase 20 status: DONE.** The four request classes can now share their buckets between api replicas through Redis.
- *Seam:* `ratelimit.Store` (`Take` and `Blocked`, with a context and an error). `Local(*Limiter)` adapts the in-process bucket, `Redis` is a generic cell rate algorithm in one Lua script (the check and the spend are one step, time comes
  from Redis's own clock, keys carry a per-class prefix and expire when the bucket would be full again), and `Tiered` puts a local bucket of the same size in front: a flood is refused without a round trip, and **a failing Redis is
  logged (at most every 30 s), counted in `cp_rate_limit_store_errors_total` and answered "allowed under the local limit"**, never a refusal. `Blocked` fails open the same way.
- *Config:* `CP_REDIS_URL` (a secret, `redis://` or `rediss://`, never echoed in errors or logs) and `CP_RATE_REDIS_TIMEOUT` (50 ms). Unset, nothing changes: every process limits on its own. `Rates.Close` runs at shutdown.
- *Ops:* a Redis in the dev compose file (127.0.0.1:16379), the alert `RateLimitStoreDown` (with a `promtool` test and a runbook section), a panel on the dashboard, and the threat model and README updated; the gaps-table row is gone.
- *Tests:* unit (against `miniredis`: burst, refill, `Retry-After`, TTL, independent and prefixed keys, `Blocked` not spending, two replicas sharing one bucket, fallback when the store fails, nothing reaches Redis once the local bucket refuses); integration against
  a real Redis: **two api replicas on one database share one anonymous burst**, a user's limit follows them from one replica to the other, a stopped Redis leaves the api limiting locally (and counts the errors), and `anon` and `auth_fail`
  (both keyed by address) do not share a bucket. 9 mutation checks, all caught: the burst arithmetic, the spend, the key prefix and the class prefix, fail-open for `Take` and for `Blocked`, the local pre-filter, the error counter, and the TTL.

#### Phase 21: Per-router credentials and per-tenant limits at the edge (closes two Phase 19 gaps)
**Phase 21 status: DONE.** Each router has a token of its own, and each organization's plan limits the requests a second it may send through the routers.
- *Credentials:* a table `edges` (migration 00023): name, SHA-256 hash of a 256-bit token, a four-character hint, last report, revocation. `transform-cp edges add NAME` prints the token once (nothing else holds it), `edges list`, `edges revoke NAME`
  (a name can be reused after revocation). `POST /internal/edge/metrics` is now always registered and looks the token up by hash: unknown or revoked is a plain 401, a client that keeps failing is refused first (the `auth_fail` class), and
  each router may report twice a second. `last_seen_at` is written at most every 20 s. The reply is `200 {"edges_live": N}` (routers heard from in the last 90 s, at least 1) instead of 204. The old shared `CP_EDGE_INGEST_TOKEN` is still
  accepted with a warning (at most one a minute) and `cp_edge_ingest_legacy_total`, until `CP_EDGE_INGEST_LEGACY=false`; on a router the same variable now means that router's own token. A router reports even when idle (that is how it is counted
  alive), so `CP_EDGE_METRICS_FLUSH` is now limited to 1 minute.
- *Limits:* plan limit `edge_requests_per_sec` (migration 00024: free 50, starter 500, pro 5000; 0 or a missing key means no limit, because a router that refused everything for a plan without the key would be an outage). `ListRoutes` joins the plan and
  `Route.OrgRate` carries it. `edge.Limits` runs before a request is proxied or a site served: the organization's bucket (burst twice the rate, the rate divided by `edges_live`, rounded up) and a client bucket per hostname and address
  (`CP_EDGE_CLIENT_PER_SEC`, 100; the address is the connection, or the last `X-Forwarded-For` entry only with `CP_EDGE_TRUST_FORWARDED`). A refusal is 429 with `Retry-After`, counted as `kind="limited"` and in the tenant's own request metrics.
  `transform plan` shows "requests per second"; OpenAPI `PlanLimits` has the field.
- *Ops:* alerts `EdgeRateLimiting` and `EdgeLegacyToken` (both info, with promtool cases and runbook sections), a runbook section "Moving routers to their own tokens", updated key-rotation rows and settings table, README, and the threat model (5.7, 5.12; the two gaps-table rows are replaced by "Routers do not use mutual TLS").
- *Tests:* unit (route table rates, division by live routers and rounding up, organizations with their own buckets, per-client and per-host keys, forged `X-Forwarded-For`, no limits configured, concurrency, idle report and the live count read from the reply, config); integration: tokens (live
  count, hash only stored, unknown/missing/revoked, name reuse, legacy on and off, repeated bad tokens, per-router report limit, touch throttle), and through real routers: an organization over its plan gets 429 and Retry-After and sees it in its metrics, a bigger plan lifts it after a reload,
  two routers learn that there are two and one learns it is alone again. 20 mutation checks (hash lookup, revocation, legacy switch, ingest limit, touch throttle, live window, legacy counter, rate division and rounding, org and client keys, forwarded address handling,
  plan read, limiter order, Retry-After, live count, idle reporting): all caught but one equivalent (an empty shared token cannot match, because an empty bearer is refused earlier).

#### Phase 22: Organization suspension, and retention with an archive (closes two Phase 19 gaps)
**Phase 22 status: DONE.** A platform administrator can take an organization offline without touching its containers, and the tables that only grow now expire into object storage.
- *Suspension:* migration 00025 (`orgs.suspended_at/reason/by`, and a trigger so the routers reload at once). `POST /orgs/{org}/suspend {reason}` and `/resume` (platform administrators, audited, timeline events `org.suspended` / `org.resumed`); the `Org` document
  carries `suspended_at` and `suspended_reason`. Enforced where requests enter: **`requireOrg`** refuses every request that is not a GET or HEAD (and any handler not behind the API chain, such as the shell socket) with `403 org_suspended` and the reason, for every role;
  a platform administrator who is a member still acts; the **routers** answer 503 "this site is unavailable" (the service-level suspension keeps its own message); a **push** is recorded `ignored` with the reason and builds nothing; **deploy hooks** answer 403; the **deployer** skips a deployment
  planned earlier; `ClaimBuild` refuses a suspended organization's builds, and suspending ends queued builds and asks running ones to stop; **open shells** close (each looks for the suspension every 5 s, so it works whichever replica suspended) and tickets are refused. Containers keep running.
  CLI: `transform org [slug]`, `org suspend <slug> --reason TEXT [--yes]`, `org resume <slug>`.
- *Retention:* plan limit `event_retention_days` (migration 00026: free 30, starter 90, pro 365; 0 or missing keeps everything) for `service_events` and `deployment_events`; `CP_AUDIT_RETENTION` (400 d) and `CP_HOST_EVENT_RETENTION` (90 d) for `audit_log` and `host_events`
  (`0` keeps them); `CP_RETENTION_INTERVAL` (1 h) and `CP_RETENTION_WITHOUT_ARCHIVE`. `internal/retention.Runner` copies batches of 5000 (by id order) to `archive/<org|platform>/<table>/<yyyy>/<mm>/<first>-<last>.ndjson.gz`, records them in `archive_batches`, and deletes **by the ids copied**;
  an advisory lock lets one replica work at a time; with no object storage nothing is deleted unless allowed. It runs from a loop in the api role (first pass a minute after start) rather than the River periodic job the plan named: River exists only with the GitHub integration, and the log and metric
  maintenance already use this pattern. `transform-cp archive get --table T [--org SLUG] [--from] [--to]` reads rows back from the index (object storage cannot be listed). Metrics `cp_retention_rows_total`, `cp_retention_runs_total`, `cp_retention_last_success_timestamp_seconds`; alert `RetentionFailing`.
- *Ops:* runbook (new alert section, the abuse incident rewritten around `org suspend`, settings table), threat model (5.15, section 6 data table, gaps table: the two rows replaced by "the archive does not expire" and "suspension leaves containers running"), README, OpenAPI.
- *Tests:* integration (api): only platform administrators suspend or resume (all roles, outsiders, anonymous; blank and overlong reasons), reads work and writes are refused with the reason for owner, admin and developer, other organizations unaffected, a platform-admin member can still act, resume restores, audit and timeline; queued builds end, running ones asked to stop, other organizations'
  untouched, and a claim is refused and works again after resume; retention per plan and per organization with the archive equal to what was deleted, a plan that says nothing keeps everything, audit and host events and the platform scope, no deletion without storage (and the run does not count as a success), a failed copy, a run interrupted after the copy, one replica at a time, `archive get`. Integration (deploy): a suspended organization's site goes
  dark at the router, an open shell is closed with `org_suspended` and the host told to cancel, a ticket from before is refused, tickets and hook refused, a push ignored, a planned deployment skipped, resume restores everything; the CLI commands; a deployment's history expires and the deployment stays. Unit: settings. 23 mutation checks (see the commit).

#### Phase 23: Firecracker builders (closes the last Phase 19 gap)
**Phase 23 status: DONE.** `CP_BUILD_SANDBOX=firecracker` builds in a microVM, one per build; `docker` stays the default. Built and run here against real KVM (nested virtualization works on this machine), not mocked.
- *Refactor first, no behaviour change:* `internal/build/docker.go` and `solve.go` now share an `engine` (the Docker connection, the builder network and the routes that close it, labels, the janitor's `Sweep`, and the whole build in `solve.go`); a sandbox
  supplies how it starts, how its log opens, and how it tells OOM and a full scratch disk. `build.Sandbox` (`Builder` + `Sweeper` + `Preflight`, `Limits`, `Close`) is what `server.Worker` holds; the existing builder suite passed unchanged on `DockerBuilder`
  before any VM code was written. `closeNetwork` became `closeNetworkWith`, which runs more commands in the same helper after the routes are closed.
- *The VM* (`internal/microvm`, `cmd/transform-vmguest`, `cmd/transform-vmrun`, `deploy/microvm/`): the **guest init** (`transform-vmguest`, PID 1, static Go) mounts proc, sys, dev and cgroup2, brings `eth0` up from `tf.*` settings on the kernel command line (it has no DHCP and no way to choose
  its own network), mounts the scratch disk on `/var/lib/buildkit`, puts BuildKit and every build step into a cgroup with the plan's process limit (`defaultCgroupParent`), listens on vsock port 1024 and carries each connection to BuildKit's socket, reaps orphans, and
  ends the VM when BuildKit exits. The **runner** (`transform-vmrun`) makes a sparse ext4 scratch disk of the plan's size in a size-limited tmpfs, writes Firecracker's configuration (vCPUs = CPUs rounded up, RAM = memory limit minus scratch disk, a read-only root drive, the scratch drive,
  one network card, one vsock; nothing else), waits for the tap device, and becomes Firecracker. Under the name `buildctl` it is also BuildKit's connection helper: the existing `docker-container://` connection runs `docker exec -i <runner> buildctl dial-stdio`, which here does Firecracker's
  `CONNECT 1024` / `OK` handshake and relays. The **image** is built by `make microvm-image`: Firecracker v1.19.0 and the Firecracker CI guest kernel 6.1.141, both pinned by sha256, the root filesystem made from `moby/buildkit:v0.35.2` (pinned by digest) plus the init with `mkfs.ext4 -d`, and
  a runner stage on Alpine. Nothing is fetched at run time.
- *`FirecrackerBuilder`* (`internal/build/firecracker.go`): starts the runner (**no capabilities and `no-new-privileges`, unprivileged, read-only root, no mounts, `/dev/kvm` and `/dev/net/tun` only**, memory = guest + scratch + 256 MiB for the VMM, CPU and 256-process limits, labels as the Docker builder so the same janitor works), then a helper that
  shares its network namespace (the only holder of `NET_ADMIN`) adds the prohibit routes (private, loopback, link-local and metadata, reserved, the host), the address translation for the VM, and the tap device **last**. Failures: the context says timeout; the guest's console says `oom` (kernel messages);
  a scratch disk that is 90% allocated says `disk` (the image is a sparse file, so the host reads the guest's use from its allocation, as a full ext4 never reaches 100%); a VM that never answers or exits says `internal`, with what it printed. `Preflight` boots one VM at start-up and says which part is missing.
  Config: `CP_BUILD_SANDBOX`, `CP_BUILD_VM_IMAGE`, `CP_BUILD_VM_BOOT_TIMEOUT` (validated: memory must exceed the scratch disk by 512 MiB). The worker logs the sandbox it runs.
- *Ops:* threat model 5.4 (the microVM sandbox, what encloses the VMM, the residual now "a VMM escape lands in a capability-less container"), the microVM row removed from the gaps table; runbook ("Choosing the build sandbox", `BuildQueueStuck` mentions VM boot failures, the worker needs `/dev/kvm`); README.
- *Tests:* the integration builder suite runs on **both** sandboxes (`make test-builders`; `BUILD_SANDBOX=firecracker FIRECRACKER_TESTS=1` for the VM): images, static sites, failing steps with output, time, scratch space, memory, process and cancellation limits, every egress route class (metadata, private ranges, the host's gateway and docker0, the VM's gateway,
  multicast, public reachable, routes immutable, no `NET_ADMIN`, no Docker socket), the janitor, and the end-to-end push. VM-only: the runner container's properties read from the running container (every process has no capabilities, none is root, `no-new-privileges`, no mounts, only two devices), the closed routes and forwarding in its network, `Preflight` (boots one, leaves nothing,
  names a missing image), a VM that cannot boot is not the user's failure. Unit: Firecracker's configuration, the guest's command line and network, the vsock handshake against a fake Firecracker (and that bytes after the answer are the guest's), the relay, the runner's host configuration, OOM and full-disk recognition, the settings.
- *Not built:* a pool of warm VMs (each build boots its own, about a second), snapshots, a layer cache between builds (still none, as before), and Firecracker's own `jailer` (the container plays its part).

### Ordering and parallelism
- **Phase 10 first.** Everything depends on its event bus, entitlements, capabilities and dashboard shell.
- **Phase 11 next.** It establishes `Merge` and the effective-spec flow, which Phases 15 and 18 extend.
- **Phases 12, 13 and 14 can then run in parallel sessions.** They touch different agent modules: `events.rs`, `logship.rs`, and the metrics field. The shared files are one `conn.rs` spawn line each and one oneof variant each in the proto, which are small merges. Each touches its own control-plane package.
- **Phase 15 depends on 14**, because per-instance metrics and draining feed the UI, and it touches deploy and edge.
- **Phase 16 can start any time after 11.**
- **Phases 17 and 18 are sequential with each other**, because both change the agent dispatcher and proto. Phase 18 depends on 15 (the `instances` rule and pinned placement).

### Critical files (on `master`)
- **Proto:** `proto/deployer.proto` (additions only; regenerate `control-plane/gen` with `buf generate`; the Rust side is rebuilt by `host-agent/build.rs`).
- **Core:** `core/spec/{spec.go,validate.go,canonical.go,transform.schema.json}`, plus the new `overrides.go`; `core/watch` key functions (bump `canonVersion`).
- **Control plane:**
  - `internal/pipeline` (settings and held pushes, service filter, sha);
  - `internal/deploy/{place.go,assemble.go}` (N placements, command, volumes, strategy) and the deployer;
  - `internal/agentgw` (new message kinds, `OpenExec`, capabilities, app ↔ instance mapping);
  - `internal/edge` (multi-upstream, draining, request telemetry);
  - `internal/store/migrations` (new migrations from `00012`);
  - `api/openapi.yaml`;
  - new packages `entitlements`, `events`, `logstore`, `metricstore`, `compute`, `settings`.
- **Agent:** `host-agent/src/{dispatch.rs,docker.rs,deploy.rs,lib.rs}`, plus new `events.rs`, `logship.rs`, `exec.rs`, `volume.rs`. Reuse `redact::Redactor`, `state::StateStore` (atomic writes), `logs.rs` streaming, `isolation.rs` (exec inherits the hardening), and `metrics.rs`'s `try_send` pattern.
- **CLI:** `cli/internal/cli/cmd_*.go` (`shell`, `deploy-hooks`, `logs` flags, `scale`, `settings`).
- **Web:** `web/src/features/{deploys,settings,events,logs,metrics,compute,environment,shell,disk,connect}`.

### Verification
- **Per phase:** in `control-plane` run `make lint test`, plus the Docker-gated integration tests (`DOCKER_TESTS=1`); in `host-agent` run `cargo clippy --all-targets -- -D warnings && cargo test && DOCKER_TESTS=1 cargo test -- --ignored`; run Playwright for the web features added; do mutation checks on every security rule added (entitlement checks, ticket binding, token compares, tenant scoping of logs, metrics and events), as earlier phases did.
- **End to end on the dev stack** (`deploy/compose.dev.yaml`, the real agent with enrolled certificates, the edge):
  1. Import the monorepo fixture.
  2. Push, and watch the Deploys page update live.
  3. Edit the start command and a health path in Settings; it redeploys without a build.
  4. Pin a manual deploy to an older sha.
  5. Trigger a deploy hook.
  6. Crash a container and see an Events entry.
  7. Search runtime logs for a line (with the secret masked).
  8. View CPU, memory and request charts after a load loop.
  9. Scale to 2 and do a rolling deploy with a load loop that sees no errors.
  10. Bulk-import a `.env` file.
  11. Open a Shell on the Free plan (refused with an upgrade prompt), then on Pro (works, audited).
  12. Attach a Disk, write a file, redeploy, and the file is still there.
  13. Open Connect and see the URLs and DNS instructions.
  14. Suspend, resume, then delete with disk retention.

## Delegation notes (for Sonnet sessions)
- One session per phase, briefed with "Implement Phase N of `control-plane/PLAN.md`". Read PLAN.md, `proto/deployer.proto` and `host-agent/README.md` first.
- If the proto must change beyond Phase 7's additive fields, stop and ask.
- Check library APIs by compiling against the versions in `go.mod`, not from memory (River, oapi-codegen strict mode, BuildKit client).
- Never log secret values, tokens or webhook bodies. Put only key names in `slog` fields.
- Docker-dependent tests are gated by `DOCKER_TESTS=1`, and touch only resources named `cp-it-*`. The host already runs unrelated `transform-*` containers.

## Verification
1. `make lint test`: unit tests (matcher, keys, spec, auth, state machines) and integration tests against testcontainers Postgres, fake OIDC and fake GitHub.
2. **Watched-folder e2e** (`tests/e2e`, `DOCKER_TESTS=1`): a fixture monorepo, real BuildKit, registry, the real Rust agent and the edge. Pushes check:
   - a README edit → nothing builds;
   - `services/api` → only api;
   - `packages/shared` → api and worker;
   - an excluded `*.md` under a watched path → nothing;
   - a revert → redeploy from cache, no build;
   - a force push → correct set;
   - a runtime-only `transform.yaml` change → redeploy, no build;
   - a bad health path → rollback, then the next push retries;
   - two rapid pushes → only the latest deploys.

   Each check asserts decisions, check-run text, builds run, and the containers on the host.
3. Multi-tenant checks:
   - org B can't read org A's projects, logs or secrets (an API test matrix over every route);
   - a builder token can't push to another org's repository;
   - containers of different orgs can't reach each other's networks.
4. Manual run: `make dev`, log in through the local transform-identity, connect a test repo via a GitHub App in a dev org, push, and watch the timeline and the live logs in the dashboard. Then `curl` the edge URL.

---

## Round 5: everything the dashboard establishes (Phases 24 to 43)

### Context
The dashboard (`../web`) was built against an in-browser mock, and its whole contract was written into `api/openapi.yaml`:
182 operations, 118 of them marked `planned` (tag plus `x-status: planned`) and excluded from code generation, so this
server answers them `404`. **The web app is the source of truth for what the system does.** Round 5 makes every one of the
182 operations real, with real backing behaviour: the edge records every request and evaluates a firewall, redirects,
routing rules, a cache and deployment protection; services sleep and wake; traces are ingested over OTLP; blob stores,
sandboxes, personal access tokens, billing, outgoing webhooks and hard deletes exist. Where the spec and the dashboard
disagree, the dashboard's code wins (what it sends and what it reads) and the spec is corrected to match it.

Facts that shape the plan (each was checked by running or reading code at `c608993`):
- `make gen` fails on the committed spec (`duplicate typename 'InsightsMetric'`); one `x-go-type-name` fixes it and then all
  182 operations generate and compile. The committed `apigen` is still the old 64-operation spec.
- Plans: this server seeds `free/starter/pro` with instance types `free/starter/standard/pro`; the dashboard, its docs,
  its pricing page and `Business_strategy.md` use `hobby/team/scale` (Team is shown as "Pro") with `nano/small/medium/large`
  and other numbers. About 140 references in `tests/` and 40 in `../cli/tests` name the old ids.
- The spec rejects things the dashboard sends: notebook input with one field, `events?kind=alert.fired`, seven trace
  filters, the redirect import answer (`{added, skipped}`), blob bytes. Two role mismatches.
- The edge only counts requests in aggregate. No request log, firewall, cache, redirects, protection, wake hold, beacon or
  trace ingest exists. The agent cannot pause a container. No tables exist for blob stores, sandboxes, PATs, billing,
  webhooks or protection. River runs only when GitHub is configured, and loops started in `App.Run` never run in tests.
- Not possible on every machine: Firecracker needs `/dev/kvm` and `internal/microvm` only runs builds (no shell, ports or
  snapshots); no billing provider, GeoIP database, SMTP server or transform-identity source is in the repository.

### Decisions (taken once; every phase follows them)
| # | Rule |
|---|---|
| D1 | Plans become `hobby`, `team`, `scale`; instance types `nano` (0.25 CPU / 256 MiB), `small` (0.5 / 512 MiB), `medium` (1 / 1 GiB), `large` (2 / 4 GiB); every number from the dashboard's catalogue (`web/src/api/mock/{data,platform,blob,account-seed}.ts`, checked against `web/docs/reference/limits.md`). One migration renames stored plan ids and instance types. |
| D2 | Plan refusals: the status each operation's spec text names; where it names none, a missing feature is `402 plan_required` (with `feature`, `required_plan`) and a count at its limit is `409 plan_limit`. Notebooks and alerts on a plan with none are `403`. The `detail` is the dashboard mock's sentence. |
| D3 | New ids are UUIDs on the wire; a malformed or unknown id is the resource's `404`. |
| D4 | Validation is `400` (`422` where the spec says so, e.g. a reserved org slug; the reserved list is the union of the spec's and `reservedSlugs`). |
| D5 | Sandboxes are hardened containers on hosts, driven through the host agent behind `sandbox.Runtime`. A Firecracker runtime is a second implementation selected by config where KVM exists. Docs and threat model say "hardened container". |
| D6 | Sleep is owned by the api role: an advisory-locked loop sleeps a service after `after_min` with no finished request and no in-flight request (the edge reports in-flight counts). One `Wake(ctx, serviceEnv)` serves `POST wake` and the edge's wake signal, and is the only clock for wake time. Hobby may pick any value up to `sleep_after_max_min`; turning sleep off without `always_on` is `402`. |
| D7 | Only `alert.fired` joins `EventKind`. The eleven webhook kinds go through a webhook outbox: the five shared timeline kinds are copied into it, and `service.sleeping`, `service.woke`, `alert.resolved`, `usage.threshold`, `member.added`, `member.removed` are emitted into it by their owners. |
| D8 | Background work is plain loops under `pg_try_advisory_lock`, registered in one list, each with an exported `RunOnce(ctx)` that tests call. Nothing new depends on River. |
| D9 | Mail: `notify.Mailer` with an SMTP implementation (`CP_SMTP_*`) and a default that logs and writes `mail_outbox`. |
| D10 | Billing: `billing.Provider{Checkout, Portal, Cancel, PaymentMethod, Invoices, HandleWebhook}`. The default `Manual` provider applies the plan through the same transaction as `SetOrgPlan`, numbers and renders invoices (PDF) itself and returns the dashboard's return URLs; it charges nothing, and the docs say so. `spent_cents` = metered usage × `CP_BILLING_RATES` (empty, so 0). Spend pause is its own org state, not operator suspension, and billing stays writable while paused. |
| D11 | Edge → api: one authenticated internal API with the per-router token (`/internal/edge/metrics` plus `requests`, `beacons`, `firewall`, `wake`), each with its own rate class and body limit. Edge-evaluated configuration rides the route snapshot, versioned per service env. One shared edge secret signs challenge and protection cookies. |
| D12 | Blob data plane on the api role, outside `/api/v1` (no 1 MiB cap, no 30 s read timeout): `PUT/GET/HEAD/DELETE /blob/v1/{store_id}/{pathname...}` and list with `Bearer trf_blob_…`; an S3-compatible front with SigV4 at `/s3/{store_id}/...`. `PUT stores/{id}/blobs` keeps the dashboard's JSON meaning and gains `application/octet-stream` for bytes. |
| D13 | Shareable protection links: the contract has only the switch. The edge accepts a signed, expiring link parameter that sets the protection cookie; links are minted by the CLI; revoking is turning the switch off or rotating the org's key. |
| D14 | PATs: `trf_pat_` + 32 alphanumerics, SHA-256 at rest, `Principal.Method = api_key`, an org scope enforced in `requireOrg`; managing tokens needs a session or a JWT. |
| D15 | Invites (approved 2026-12-21): no operation creates one. `addMember` for an e-mail with no account keeps answering `404`, records an invite for that e-mail, org and role, and says so in `detail`; the invite appears in `GET /me/invites` after that person signs in, and `acceptInvite` adds the membership. |

What stays honest where this repository cannot be complete, with the working default behind each interface:
billing (`Manual`); metered spend (no rates, so 0); micro-VM sandboxes (container runtime; Firecracker where KVM exists);
sandbox images (`CP_SANDBOX_IMAGE_<RUNTIME>`, unconfigured runtime is `503`); transform-identity (GitHub linking is real,
e-mail and Google are shown from the session's claims and linked at the identity site; `deleteMe` disables the local
account); GeoIP and ASN (`edge.Geo`: trusted headers from a fronting proxy, else empty, shown as Unknown; a MaxMind-format
reader behind `CP_EDGE_GEOIP_FILE`); verified bots (`edge.Bots`: embedded user-agent table, `verified` only for embedded
ranges); DNS and TLS (single-label names under the platform domain so the wildcard certificate covers them:
`<id>-<port>--sbx.<domain>`, `<store>--blob.<domain>`, `s3-<region>.<domain>`, `otel.<domain>`); mail (log and outbox);
the bot challenge (a JavaScript proof-of-work interstitial, called "browser check"); request-log volume (Postgres with short
raw retention and weighted down-sampling, exact totals stay in `request_metrics`). Excluded by the web app itself: Flags, AI
Gateway, the AI assistants, the OWASP ruleset, drag-reorder of firewall rules, the dotted CDN map, custom analytics events,
account-level billing pages, a per-person notification inbox.

### Rules for shared files
- Generated files are never merged by hand (`internal/api/apigen`, `internal/store/db`, `gen/`, `web/src/api/schema.d.ts`,
  `api/API_REFERENCE.md`): take either side and regenerate (`make gen`, `npm run gen:api`, `npm run docs:api`).
- After Phase 24 a phase edits only its own operations in `openapi.yaml`, and removes their `planned` tag and `x-status`
  when they are done. Shape changes go through Phase 24.
- One migration file per phase with the number below; one query file per phase; one handler file per tag (Phase 24 creates
  it with stubs); one config file per phase with settings, plus the operator-docs lines `tests/unit/docs` checks.
- Wiring (`internal/server/server.go`, `api.Server` fields, the edge stage list, the route loader list, background tasks)
  gets one registration point per kind in Phases 26 and 27; a phase adds one line to each it needs.
- Tests live under `tests/` only. Product observability tests do not go in `tests/*/observability` (the operator's
  Prometheus rules own it).

### Foundation (sequential)
#### Phase 24: Contract baseline
**Phase 24 status: DONE.** All 182 operations are generated and routed; the 118 still marked `planned` answer
`501 not_implemented` from `internal/api/stubs_<tag>.go`, and `tests/unit/api/planned_test.go` fails when a mark and a stub
disagree. The spec parses under strict YAML (ten flow-mapping descriptions quoted). Builder integration tests cannot run on
a kernel without IPv6 sysctls (runc refuses the builder's `disable_ipv6`); every other integration package passes.
`openapi.yaml`: `x-go-type-name: InsightsMetricName` on `Insights.properties.metric`; quote the description that contains
`?ticket=` so strict YAML parsers read the file; the seven `listTraces` filter parameters; `importRedirects` answers
`{added, skipped}`; optional notebook fields; `alert.fired` in `EventKind`; `format: double` on sums and percentiles;
`from`/`to` on `BlobUsage`; the dashboard's action names in `ActionValue` (`ratelimit`, `response_header`,
`request_header`); roles of `removePersistentAction` and `getTracingConfig` as the dashboard calls them; an
`application/octet-stream` body on `putBlob`. `oapi-codegen.yaml`: `always-prefix-enum-values: true`, and remove
`exclude-tags` (the `planned` marks stay as the progress ledger). `make gen`; fix the renamed disk constants; one stub
file per tag answering `501 not_implemented`; `wake_p50`, `wake_p95`, `wakes` in `metricstore.Catalog`; `alert.fired` in
`internal/events`. Web: `npm run gen:api`, `npm run docs:api`.

#### Phase 25: Plans and limits (migration 00027)
**Phase 25 status: DONE.** Organizations moved free→hobby, starter→team, pro→scale; instance overrides moved to
`nano/small/medium/large`, and the old size names stay readable as aliases (`compute.Catalog`), so an older
`transform.yaml` keeps deploying. `getPlatformLimits` and `getOrgUsage` are served. Tests of retention mechanics pin the
retention they exercise (`w.retentionDays`) instead of depending on catalogue numbers, which `plans_test.go` checks.
D1 in one change: plans, instance catalogue, every `PlatformLimits` key, blob per-store limits, `sandbox_max_min`,
`always_on`, `sleep_after_max_min`, `deployment_protection` in `entitlements.Limits`; the 409 helper (D2); the reserved
slug union and 422; `getPlatformLimits` and `getOrgUsage` (new queries for instances and the largest disk); every test and
CLI test that names an old plan or instance type.

#### Phase 26: Background runner, outbox, mail, seeders (migration 00028)
**Phase 26 status: DONE.** `internal/background` (advisory-locked loops, `RunOnce`/`RunAll`, `support.WithBackground`),
`webhook_outbox` with `webhooks.Emit` and the copy of shared timeline kinds in `events.Record`, `mail_outbox` with
`notify.Queue` and an SMTP `Sender` task (`CP_SMTP_*`), and `tests/support/seed.go`. The system-actor audit helper and the
409 helper are written with their first caller (kept out until then so nothing unused ships).
`internal/background` (D8) with `RunOnce`; the webhook outbox and `webhooks.Emit` (D7); `notify.Mailer` and `mail_outbox`
(D9); a system-actor audit helper; `tests/support/seed.go` (`SeedOrg`, `SetPlan`, `SeedProject`, `SeedServiceEnv`) moved out
of `tests/integration/api`; a `StartApp` option to run background tasks.

#### Phase 27: Edge skeleton, rules engine and request log (migration 00029)
**Phase 27 status: DONE.** `internal/rules` (27a); the request log from router to summary (27b: `requestlog.Record`,
`Telemetry.AddRecord`, `POST /internal/edge/requests`, `edge_requests` by day with weighted thinning and plan retention,
`getEdgeSummary`, `getObservabilitySummary`); the stage skeleton (27c: `edge.Exchange`, `Stage`, the fixed order in
`internal/edge/stages.go`, `Route.{ProjectID, Environment, IsDefault, Env}`, `Loader.Sources` with the old table kept on
any failure, `SystemHosts`, `Exchange.SetResponseHeader`). Geo: trusted headers only; bots: embedded table.
`edge.Route` gains project, environment, default-environment flag and a versioned `Env` config; the loader takes a list of
config loaders and keeps the old table on any error. `Handler.ServeHTTP` becomes a fixed order of nil-able stages, each
implemented by one phase in its own file: system hosts, firewall, protection, reserved `/_transform/` paths, redirects,
routing, cache, sleep, upstream. A per-request exchange carries client facts (`ip` honouring `TrustForwarded`, country,
ASN, bot, scheme, protocol) from `Geo` and `Bots`, TTFB and byte counters, and in-flight counts per service env.
`internal/rules`: conditions, operators, RE2 compile with the dashboard's error sentences, path patterns (`:name`, `*`),
shared by firewall, CDN and observability. Request records (the columns every reader needs: time, org, service env,
weight `w`, host, path, route, method, status, ms, ttfb, bytes in/out, cache, ip, country, asn, as_name, ua, bot name,
category and verified, referrer, five UTM values, router, firewall action and rule) go to a bounded buffer and to
`POST /internal/edge/requests`; `internal/requestlog` stores them in day partitions without foreign keys, keeps raw rows for
a configurable window, down-samples older ones with a weight, and expires them by `metrics_retention_days`. Every reader
sums `w`. `getEdgeSummary` and `getObservabilitySummary` prove the store end to end.

#### Phase 28: Core, proto and agent baseline (parallel with 27)
**Phase 28 status: DONE.** `core/spec`: `run.sleep.{enabled,after}` (kind `bool` added), with `Default` and `Live` on
`Setting`, `NeedsDeploy`, `SleepConfig`; kept out of the runtime spec and release key (tested). The control plane deploys
nothing for a sleep-only change and refuses what the plan lacks with the dashboard's sentences; the CLI says the change took
effect. Proto: `SleepContainer` 21, `WakeContainer` 22, `SnapshotContainer` 23, `WakeResult` 6, `SnapshotResult` 7,
`ExecStart.env` 6 and `workdir` 7; the gateway accepts and keeps them and forwards the exec fields across replicas;
capabilities may number 32. The agent pauses and resumes containers (`sleep` capability, tested against Docker) and answers
`snapshot_container` UNIMPLEMENTED until Phase 40, which also adds the sandbox app-name prefix with its callers.
`core/spec`: `run.sleep.enabled` (new kind `bool`) and `run.sleep.after`, with defaults, applied live, kept out of the
release key. `proto/deployer.proto`, once: `SleepContainer = 21`, `WakeContainer = 22`, `SnapshotContainer = 23` in the
command payload, `CommandResult.detail` `wake = 6`, `snapshot = 7`, `ExecStart.env = 6`, `workdir = 7`, capabilities
`sleep`, `sandbox`. The gateway's `commandKind`, `resultJSON`, peer exec and `fakeagent` accept them; the agent answers
them unimplemented until Phases 38 and 40. A second app-name prefix for sandboxes in `ParseApp` and its callers.

### Features (parallel after the foundation; each owns its files)
| Phase | Scope | Migration | After |
|---|---|---|---|
| 29 Account | `updateMe`, `deleteMe`, tokens, invites (D15), identities, notification prefs; PAT bearer (D14); CLI `login --token` | 00030 | 24, 26 |
| 30 Billing | billing, checkout, portal, cancel, spend and pause, invoices and PDF; usage-threshold task | 00031 | 25, 26 |
| 31 Webhooks and notifications | webhooks (6); delivery worker over the outbox, HMAC signature, SSRF dial guard, delivery log; mail per preference | 00032 | 26 (29 for prefs) |
| 32 Protection | org and project protection; edge stage (password form, members round trip, signed cookie, link parameter); CLI link minting | 00033 | 25, 27 |
| 33 Firewall | config draft, publish, discard, attack mode, traffic, bots, audit, persistent actions; edge stage in the dashboard's decision order, rate-limit counters, browser check, persistent actions reported back | 00034 | 25, 27 |
| 34 CDN | summary, purge, redirects, import, routing rules, order, history; edge stages redirects, routing, cache (Cache-Tag index, purge by tag, path prefix or all) | 00035 | 25, 27 |
| 35 Observability | query engine, notebooks, alerts; alert task every minute; `alert.fired`, `alert.resolved` | 00036 | 25, 26, 27 |
| 36 Traces | OTLP/HTTP ingest (protobuf and JSON, gzip) with a token per service env; span store with retention; search grammar and facets; trace read; tracing config | 00037 | 24, 26, 27 |
| 37 Analytics and Speed Insights | config, analytics from the request log (page view, visitor, session, bounce, UA parsing, UTM), `/_transform/insights.js` and the beacon, percentiles and RES scoring | 00038 | 25, 27 |
| 38 Sleep and wake | settings without a deployment, idle task, edge hold and wake signal, agent pause and resume, `POST wake`, sleep state in instances and service envs, wake series, CLI `transform wake` | 00039 | 25, 27, 28 |
| 39 Blob stores | stores, regions from config, objects and folders, streamed upload, tokens, S3 keys, connections writing env vars, rotation with overlap, usage counters, `env-local`, data plane and S3 front (D12) | 00040 | 25, 26, 27 |
| 40 Sandboxes | runtime interface and agent backend (D5), ports through the edge, shell socket, env, extend, snapshots to the registry, expiry task, logs, usage; CLI `transform sandbox` create, exec, shell, snapshot, stop | 00041 | 25, 26, 27, 28 |
| 41 Views and the embedded dashboard | `listDisks`, `listDaemons` (restarts inside `from`/`to`); `internal/web` serves the built dashboard with an SPA fallback; `web/vite.config.ts` proxies the api port with WebSockets | none | 25 |
| 42 Delete | `deleteOrg`, `deleteProject`: mark, clean hosts, registry, blob prefixes and volumes, then delete rows | 00042 | 26 (reads 30, 33, 39, 40 tables) |
| 43 Integration | remove the last `planned` marks and the tag; rewrite `web/tests/contract/openapi.test.ts`; an RBAC matrix test over all 182 operations; a test that replays the mock's routes against this server; README, threat model, runbook, `web/API_REQUESTS.md`, `web/docs/reference/rest-api.md` | none | all |

Contention after the foundation: `internal/server/server.go` (one line from 30, 32, 36, 39, 40, 41);
`queries/edge.sql` and the loader list (each phase adds its own query; only 30, 38 and 40 change `ListRoutes`, in that
order); `handlers_instances.go` (38, 41); `requireOrg` (29, 30).

### Feature status
- **Phase 29: DONE.** `internal/api/handlers_me.go` (13 operations), `internal/auth/pat.go` (`trf_pat_` bearer, `Principal.OrgScope`
  enforced in `requireOrg`, `GetMe`, `ListOrgs`, `CreateOrg`), invitations recorded by `addMember` (D15) and mailed,
  `member.added`/`member.removed` emitted to the webhook outbox, CLI `login --token`. E-mail and Google sign-in methods are
  transform-identity's: listed from the account's e-mail and linked at the identity site.

- **Phase 30: DONE.** `internal/billing` (`Provider` with `Manual` and `External`, webhook signatures, `Rates`, invoice PDF),
  `handlers_billing.go` (9 operations), `POST /webhooks/billing`, migration 00031 (prices on plans, `billing_accounts`, `invoices`,
  `usage_alerts`), tasks `billing-spend` (period, alerts, pause and lift) and `usage-threshold` (80% of services, domains, builds a
  day), spend pause at the edge (`Route.SpendPaused`, 503).

- **Phase 31: DONE.** Migration 00032 (`webhooks`, `webhook_deliveries`), `handlers_webhooks.go` (6 operations; secrets sealed
  with the vault, 10 a team, 422 and 409 with the dashboard's sentences), `webhook_tasks.go` (`webhook-dispatch`: outbox to
  deliveries and mail per preferences for `deploy.failed` and `alert.fired`, sends with backoff 1m/5m/30m/2h; `webhook-prune`),
  `internal/webhooks/deliver.go` (envelope, HMAC, the public-address dial guard, no proxy or redirects), `CP_WEBHOOK_*`.

- **Phase 32: DONE.** Migration 00033 (`platform_keys`, `org_protection`, `project_protection`, route notifications),
  `internal/protection` (argon2id, purpose-bound HMAC tokens, `Policy.Admits`), `handlers_protection.go` (4 operations plus
  `createProtectionLink`, and `GET /protection/authorize` for the members round trip), the router's `ProtectionSource` and
  `ProtectionStage` (password form, members redirect and callback, links, cookie removed before the service),
  `CP_EDGE_API_ORIGIN`, CLI `transform protection link`. D13 as built: the api mints links (the CLI asks it), because
  only the api and the routers hold the key.

- **Phase 33: DONE.** Migration 00034 (`firewall_configs`, `firewall_audit`, `firewall_persistent`, route notifications),
  `internal/firewall` (checks and change sentences ported from the dashboard, the decision engine in Execution Order),
  `handlers_firewall.go` (10 operations), `requestlog.FirewallTraffic` and `FirewallBots`, the router's `FirewallSource`,
  `FirewallStage` and `ChallengeStage` (browser check with a proof of work, tested by running its script in Node),
  persistent actions reported by routers and enforced by all, system bypasses that skip the per-client limit, and
  limit refusals recorded as `rate_limited` by "System Rules".

- **Phase 34: DONE.** Migration 00035 (`cdn_redirects`, `cdn_routes`, `cdn_history`, `cdn_purges`, route notifications),
  `internal/cdn` (checks from the dashboard, the compiled router, the bounded edge cache with tags and purges),
  `handlers_cdn.go` (14 operations), `requestlog.CdnSummary`, the router's `CdnSource` (purges applied in order, once),
  `RedirectStage`, `RoutingStage` (guarded external rewrites) and `CacheStage`, `CP_EDGE_CACHE_MB`.

- **Phase 35: DONE.** Migration 00036 (`notebooks`, `alerts`), `requestlog.Run` (metrics, aggregations, breakdowns, filters
  as parameterised SQL over fixed expressions), `handlers_observability.go` (10 operations; plan gates as the read-only
  Query page draws them), the `alerts` task (alert.fired through events.Record, alert.resolved through the outbox).

- **Phase 36: DONE.** Migration 00037 (`spans`), `internal/traces` (stateless ingest tokens, OTLP protobuf and JSON with
  hex ids, the search grammar), `POST /otlp/v1/traces`, `handlers_traces.go` (3 operations), `spans-prune`,
  `CP_OTLP_ENDPOINT`; tested by exporting with the OpenTelemetry SDK's HTTP exporter.

- **Phase 37: DONE.** Migration 00038 (`web_stats`, `web_vitals`), `requestlog.Analytics` (page views, visitors, sessions and
  bounces, thirteen cards with the dashboard's UA parsing, filters), `internal/webstats` (scores, RES, summaries, the
  beacon script and its checks), the router's `WebSource` and `BeaconStage`, `Telemetry.AddVital`, `POST
  /internal/edge/vitals`, `handlers_webstats.go` (6 operations), `vitals-prune`.

- **Phase 38: DONE.** Migration 00039 (`service_envs.slept_at` with route notifications, `service_wakes`), the `sleep` task
  (settings from the base spec and overrides, the plan's caps), `Wake` (one per service and replica, the hosts' answers
  awaited), `POST /internal/edge/wake`, `wakeServiceEnv`, sleep state on service environments and instances, the wake
  series, the router's `SleepStage` (requests held while the service wakes); tested end to end in the deploy suite.

- **Phase 39: DONE.** Migration 00040 (stores, objects as the index, connections, hashed tokens, sealed S3 keys, hourly
  usage), `handlers_blobstores.go` (21 operations; connections write sealed variables), `blob_dataplane.go` (`/blob/v1` with
  tokens and public reads, an S3-compatible API with SigV4 and aws-chunked bodies at `/s3` or `CP_BLOB_S3_HOST`),
  `CP_BLOB_REGIONS`, `CP_BLOB_PUBLIC_URL`; tested with minio-go as the S3 client.
- **Phase 40: DONE.** Migration 00041 (sandboxes, their ports, log and snapshots; shell tickets for sandboxes).
  `internal/sandbox`: the dashboard's checks, sealed variables, and `Runtime` with the agent backend (placement shared with
  services, ports from the hosts' range, derived command ids). 13 operations, the sandbox shell socket (the service shell's
  session code, shared), the `sandboxes` task (timeouts, starts and snapshots nobody waited for), routes at
  `<id>-<port>.<CP_SANDBOX_DOMAIN>`, usage from metrics reports, `x-<id>` app names in the gateway. Agent: the sandbox
  hardening profile, `AGENT_SANDBOX_RUNTIME`, exec variables and directory (`exec_env`), `snapshot_container` (commit,
  push, remove). CLI `transform sandbox`. Tested against a scripted host, and end to end with the real agent, a real
  registry and the router.
- **Phase 41: DONE.** `listDisks` (every disk with data, as the service's disk page shows it, with totals and the plan's
  cap) and `listDaemons` (a project's active container services from their instances page: running and desired,
  state, the live release, restarts, crashes and OOM kills in the window; sorted). `internal/web` serves `CP_WEB_DIR`
  with an SPA fallback that never shadows the control plane's paths; `web/vite.config.ts` proxies `/api` with
  WebSockets, `/auth`, `/blob` and `/protection`.
- **Phase 42: DONE.** Migration 00042 (`deleting_at`, `deletion_stopped_at` on projects and orgs). `deleteProject` (admin,
  the repository's name) and `deleteOrg` (owner, the slug; a paid plan is canceled first) mark, which hides them from
  every lookup and from the routers; the `deletions` task cancels deployments, removes containers and sandboxes, has
  disks deleted through the disk janitor and waits for it (a day at most), deletes object storage by prefix
  (`blob.PrefixDeleter`: build and runtime logs, sites, blob stores, archives) and the unkeyed rows, then the rows. The
  last planned operations are served, and the 501 helper is gone.
- **Phase 43: DONE.** No operation, tag or description is planned any more; the 64 older operations declare
  `x-min-role` (`user` and `platform_admin` outside an organization). `tests/unit/api/contract_test.go` replaces the
  planned ledger (and `api/unplan.py` is gone); `tests/integration/api/rbac_matrix_test.go` builds a valid body for every
  organization operation from its schema and checks every role below its own is refused and its own is not (157
  operations). `web/tests/contract/openapi.test.ts` checks every mock route is an operation, nothing is planned and every
  operation names its role. README, runbook (sandboxes, deletions, registry garbage collection), threat model,
  `web/API_REQUESTS.md`, `web/docs/reference/rest-api.md` and the generated API reference say what is now true. The
  real-agent tests run against the release agent (`cargo build --release` in `host-agent`). The dashboard's build is
  served by this server and crawled in Chromium (`tests/integration/api/dashboard_test.go`, `testdata/crawl.mjs`): 79
  pages from the organization, a project, a service and the account, with no request the server does not know, refuses
  as malformed or fails on, and no page error.

### Phase 44: wake in milliseconds

The site says a sleeping service wakes in milliseconds (Business_strategy.md §1, §9: **MEASURE** before printing a number).
What a visitor pays is the time from the router receiving the request to the request reaching the woken container. The
benchmark (`tests/integration/deploy/wake_bench_realagent_test.go`: real router, control plane, gateway, release agent
and Docker; cold request minus the warm one after it) measured it before this phase: **p50 301.6 ms** over 8 cycles,
while the control plane recorded 53 ms. Docker's own unpause is about 9 ms on the same machine. Where the time went:

| Step | Before | After |
|---|---|---|
| Router asks the control plane | POST, answered 202 at once | POST that answers when the hosts have resumed it |
| Control plane waits for the agent's result | polls the command row every 50 ms | woken by the result itself (in-process); polls every 10 ms only for a session on another replica |
| Agent | inspect (ownership), inspect (state), unpause | one inspect, unpause |
| Router learns it is awake | `MarkAwake` NOTIFY, 200 ms debounce, full route reload, 50 ms poll | the answer to its POST |

Also a bug found by the benchmark: the router asked once per service per 10 s, so a service that fell asleep again within
10 s of a wake was never asked to wake and its next visitor waited 30 s for a 503. The ask is now single-flight per sleep
episode: one call in flight, shared by every request that arrives meanwhile; the next request after it ends may ask again.

The router keeps a woken service's held route (a paused container keeps its address and port) and trusts the answer
over a table loaded before it; a table loaded after the wake is believed (it may say asleep again). Old control planes
answer 202: the router then waits for the table as before. The control plane records what it measured
(`service_wakes.ms`, from the ask to the hosts' confirmation); the benchmark records what the visitor waited.
Target: p50 at or under 38 ms.

- **Phase 44: DONE.** All four changes above, the rate limit (wake asks were counted against the router's report bucket,
  120 a minute with a burst of 10, so the 41st wake in a burst was refused: they have their own, 1,200 a minute with a
  burst of 100, and skip the "last seen" write), and router unit tests for the shared ask, the immediate second wake, the
  202 fallback and a failed wake. Benchmark, 200 wakes on a 4-CPU development container: wake cost **p50 20.8 ms, p95
  27.1 ms, max 35.4 ms** (cold time to first byte p50 22.2 ms against 1.3 ms warm); the control plane recorded p50 16 ms.
  Every one of the 200 was under 38 ms. Not measured: production hosts under load, more than one replica (an answer
  from another replica's session is read every 10 ms), more than one instance per service.

Not in this phase: waking on the TLS ClientHello (SNI) so the wake overlaps the handshake,
and thawing the cgroup directly instead of through Docker.

### Verification (every phase)
- `make lint test` and `DOCKER_TESTS=1` integration tests in `control-plane`; `go test ./...` and lint in `../core` and
  `../cli` when touched; `cargo clippy --all-targets -- -D warnings && cargo test` in `../host-agent` when touched;
  `npm run typecheck && npm test && npm run build` in `../web`.
- Each operation is tested for its role, another org's id (404), its plan gate and the dashboard's error sentences.
- Mutation checks on every security rule added: token hashing and compares, org scoping of request records, spans and
  blobs, signed cookies, SigV4, webhook signatures, the SSRF guard.
- Phase 43 runs the dashboard against this server and opens every route (done: the dashboard crawl test).
