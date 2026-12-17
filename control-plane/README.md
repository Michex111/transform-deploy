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
