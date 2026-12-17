# control-plane

The control plane for the Transform deploy platform (Go). It receives GitHub push
webhooks, works out which services' watched folders changed, builds only those, and
tells host agents (`../host-agent`) to deploy them. See [PLAN.md](PLAN.md) for the
design and the phase list; this file is only about working in the repo.

## Setup

Go is installed in user space; there is nothing global to install.

```bash
export PATH=$HOME/.local/go/bin:$PATH     # the Makefile also sets this
make help
```

Dev tools (buf, sqlc, goose, golangci-lint, oapi-codegen, the protobuf plugins) are
`go tool` dependencies pinned in `go.mod`, so `go tool buf ...` always uses the pinned
version.

## Everyday commands

| Command | What it does |
|---|---|
| `make gen` | regenerate `gen/` from `../proto/deployer.proto` (generated files are committed) |
| `make build` | build `transform-cp` and `transform` into `bin/` |
| `make test` | tests that need no Docker |
| `make test-docker` | everything, including Docker-backed tests (`DOCKER_TESTS=1`) |
| `make lint` | layout check, `go vet`, golangci-lint |
| `make dev` / `make down` | start / stop Postgres, registry and S3 mock for local work |
| `make clean-it` | remove containers left behind by an interrupted Docker test |

## The `transform` command

```bash
make build
bin/transform config validate            # check ./transform.yaml, including paths against HEAD
bin/transform why                        # which files are inputs of each service, and which pattern selects them
bin/transform why --base <deployed-sha>  # what a push from that commit to HEAD would build, and why
bin/transform config schema > transform.schema.json   # for editor autocompletion
```

Watch patterns are gitignore-style: `services/api/**`, `packages/shared`, `!**/*.md`; the last
pattern that matches a file wins. The full rules are in the package comment of `internal/glob`.

## Running the API

```bash
make dev                                   # Postgres, registry, S3 mock on 127.0.0.1
cp deploy/dev.env.example .env             # then edit: session secret, identity client
set -a; . ./.env; set +a
make build && bin/transform-cp api         # migrates (in development), then serves
```

`transform-cp migrate` applies migrations and exits (use it in production, where the
`api` role does not migrate unless `CP_AUTO_MIGRATE=true`). The process starts even when
transform-identity is down: health and existing sessions keep working, sign-in answers 503.

### Signing in and the API

- **Browser:** `GET /auth/login` runs an authorization-code + PKCE login with transform-identity
  and sets a session cookie. `GET /api/v1/me` returns the user, their organizations and the CSRF
  token to send as `X-CSRF-Token` on `POST/PATCH/DELETE`.
- **Scripts and the CLI:** `Authorization: Bearer <identity access token>` (must have audience
  `CP_IDENTITY_AUDIENCES` and the `api:full` scope) or an identity API key (`Authorization: Bearer
  tr_...` or `X-API-Key`). An access token for this audience is requested with `resource=<audience>`.
- The API is described by [api/openapi.yaml](api/openapi.yaml); errors are RFC 9457 problem+json.
  Run `make gen` after editing it, the SQL queries or the migrations.

### GitHub

Connecting repositories needs a **GitHub App** (Settings → Developer settings → GitHub Apps).
Without one the API runs and every GitHub route answers 404/501.

| Setting in GitHub | Value |
| --- | --- |
| Webhook URL / secret | `<CP_PUBLIC_URL>/webhooks/github` / the value you give `CP_GITHUB_WEBHOOK_SECRET` (16+ chars) |
| Callback URL | `<CP_PUBLIC_URL>/auth/github/callback` |
| Setup URL | the same URL, with **Redirect on update** off |
| Request user authorization (OAuth) during installation | **on** (the connect flow needs it to verify the user) |
| Repository permissions | Contents: read, Metadata: read, Checks: read & write |
| Subscribe to events | Push (the installation events are delivered to every app) |

Then set `CP_GITHUB_APP_ID`, `CP_GITHUB_APP_SLUG`, `CP_GITHUB_PRIVATE_KEY` (the PEM; or `_FILE`),
`CP_GITHUB_WEBHOOK_SECRET`, `CP_GITHUB_CLIENT_ID` and `CP_GITHUB_CLIENT_SECRET` (all or none),
and `CP_MIRROR_DIR` (where bare git mirrors are cached; needs a persistent disk in production).

- **Connect an organization:** a signed-in admin opens `/auth/github/install?org=<slug>`. The
  control plane binds the installation only if that GitHub user can access it (this stops anyone
  claiming another company's installation by editing the callback URL), and an installation belongs
  to one organization.
- **Sign in with GitHub:** `/auth/github/login`. A GitHub account that is not linked yet goes through
  transform-identity first and is linked when that completes. `/auth/github/link` links GitHub to the
  signed-in user.
- **Import a repository:** `GET /api/v1/orgs/{org}/github/installations/{id}/repos`, then
  `POST /api/v1/orgs/{org}/projects` (creates the project, a `production` environment on the default
  branch, and resolves the branch head). `GET .../projects/{id}/pushes` is the timeline: for every push,
  what each service decided (build, redeploy or skip) and which watched files caused it.
- A push resolves in a background job (River, on the same Postgres): spec at the pushed commit → watch
  decisions → builds queued → a GitHub check run with the table. A broken `transform.yaml` fails the check
  with line-numbered annotations and deploys nothing. **Nothing is built or deployed yet:** builds
  are queued for Phase 5 and deployment arrives in Phase 6.

### Host agents

Deploy hosts run `transform-agent` (see `../host-agent`), which **dials out** to the gateway over one
mutually authenticated gRPC stream. The control plane has its own CA for this; nothing is trusted from
the public PKI.

```bash
transform-cp ca init --dir /etc/transform-cp/ca --server-name cp.example.com   # once; never replaced
export CP_AGENT_CA_DIR=/etc/transform-cp/ca CP_AGENT_ADDR=0.0.0.0:7443          # then start `transform-cp api`
transform-cp hosts enroll web-1 --out ./web-1-creds                             # agent.pem, agent.key, ca.pem
```

Copy the bundle to the host and run the agent with `AGENT_ID=web-1`, `AGENT_CONTROL_PLANE_URL=https://cp.example.com:7443`,
`AGENT_TLS_{CERT,KEY,CA}` and `AGENT_TLS_DOMAIN=cp.example.com`. A certificate is accepted only if it was signed by
this CA, its CN equals the agent id in the agent's Hello, the host is enrolled and enabled, **and it is the one
certificate the host was last issued** (`hosts enroll NAME --rotate` revokes the old one at once). Certificates
last a year; rotate before then. `hosts list|disable|enable` manage hosts; disabling drops a connected agent.

Several replicas can run against one database. Each host's session lives on exactly one replica; the others
reach it through the peer API (`CP_PEER_ADDR`, `CP_PEER_ADVERTISE`, `CP_PEER_TOKEN`): keep it on a private
network or give it an https advertise URL. A replica that dies is noticed by the others within about a minute
(its sessions stop refreshing), and the hosts it held go offline until they reconnect.

Commands are rows in `agent_commands` (a durable outbox): `Gateway.Submit` stores one and wakes the holder; it is
sent when the host is connected, resent after a reconnect if the agent never accepted it, and marked
**interrupted** (never silently retried) if the connection broke while the agent was running it. Payloads are
sealed at rest because deploys carry secret values, and erased when the command finishes. Admin API:
`GET /api/v1/hosts`, `GET /api/v1/hosts/{id}`, `POST .../disable|enable` (platform admins only).

### Configuration

All settings are `CP_*` environment variables; any secret can instead be read from a file with
`CP_<NAME>_FILE`. Invalid configuration lists every problem and exits with status 2.

| Variable | Default | |
| --- | --- | --- |
| `CP_ENV` | `development` | `production` requires https and the two client secrets below |
| `CP_PUBLIC_URL` | required | the origin users reach this on; sets cookie names and the login redirect |
| `CP_DATABASE_URL` | required | |
| `CP_SESSION_SECRET` | required | at least 32 bytes; seals the login-state cookie and derives CSRF tokens |
| `CP_IDENTITY_ISSUER` | required | transform-identity's issuer URL |
| `CP_OIDC_CLIENT_ID` / `_SECRET` | id required | the control plane's registered OAuth client |
| `CP_IDENTITY_AUDIENCES` | `transform-cp` | accepted `aud` values of bearer tokens |
| `CP_INTROSPECTION_CLIENT_ID` / `_SECRET` | unset | enables API keys; set both or neither |
| `CP_REQUIRED_SCOPE` | `api:full` | scope bearer tokens and API keys must carry |
| `CP_BOOTSTRAP_ADMIN_SUBS` | unset | comma-separated identity subjects made platform admins at startup |
| `CP_HTTP_ADDR` / `CP_METRICS_ADDR` | `127.0.0.1:8081` / `127.0.0.1:9464` | metrics are never on the public listener; empty disables |
| `CP_SESSION_TTL` / `CP_SESSION_IDLE_TTL` | `168h` / `12h` | |
| `CP_API_KEY_CACHE_TTL` / `_NEGATIVE_CACHE_TTL` | `60s` / `5s` | a revoked API key keeps working for up to the first |
| `CP_JWT_CLOCK_SKEW` | `30s` | |
| `CP_AUTO_MIGRATE` | true in development | |
| `CP_ALLOW_INSECURE_HTTP` | `false` | development only; refused in production |
| `CP_GITHUB_*` | unset | the GitHub App, see above; `CP_GITHUB_API_URL` / `_WEB_URL` default to github.com (override for GitHub Enterprise) |
| `CP_MIRROR_DIR` | `data/mirrors` | git mirror cache; required in production when GitHub is enabled |
| `CP_AGENT_ADDR` | unset | the gateway's gRPC listen address; unset turns the gateway off |
| `CP_AGENT_CA_DIR` | required with the above | made by `transform-cp ca init`; the CA key must be mode 0600 |
| `CP_AGENT_HEARTBEAT_TIMEOUT` / `_HELLO_TIMEOUT` | `45s` / `10s` | silence that ends a session / time allowed to say Hello |
| `CP_PEER_ADDR` / `_ADVERTISE` / `_TOKEN` | unset | peer API for multi-replica; token is 32+ characters |
| `CP_LOG_LEVEL` | `info` | |

## Rules

- **All tests live in `tests/`.** No `_test.go` under `internal/`, `cmd/` or `gen/`;
  `make lint` fails if one appears. Items a test needs are exported. Shared helpers
  are in `tests/support/`.
- Docker-backed tests skip unless `DOCKER_TESTS=1`, and only create containers named
  `cp-it-*` labeled `cp-it=true`. The machine also runs unrelated `transform-*`
  containers; never touch them.
- The shared proto is not edited from here. `buf.gen.yaml` supplies `go_package`.

## Dev stack ports (all on 127.0.0.1)

| Service | Port |
|---|---|
| Postgres (`cp`/`cp`/`cp`) | 15432 |
| Registry | 15000 |
| S3 mock (bucket `cp-dev`) | 19090 |
| BuildKit (`--profile build`) | 11234 |

These avoid 5432 and 8080, which other stacks on this machine already use.
