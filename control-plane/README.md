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
| `make build` | build `transform-cp` into `bin/` (the `transform` command is in `../cli`) |
| `make test` | tests that need no Docker |
| `make test-docker` | everything, including Docker-backed tests (`DOCKER_TESTS=1`) |
| `make microvm-image` | build the Firecracker builder's runner image (`transform-vmrunner:dev`) |
| `make test-builders` | the builder suite on both sandboxes (the microVM one needs `/dev/kvm` and the image) |
| `make lint` | layout check, `go vet`, golangci-lint |
| `make dev` / `make down` | start / stop Postgres, registry and S3 mock for local work |
| `make clean-it` | remove containers left behind by an interrupted Docker test |

## The `transform` command and shared code

The command line client is its own module, [`../cli`](../cli/README.md) (`make -C ../cli build`). The code the
control plane and the command share (`spec`, `glob`, `watch`, `gitmirror`: reading `transform.yaml` and deciding
which services a change affects) is the module [`../core`](../core). This module reaches it with a `replace`
directive in `go.mod`, so edit it in place. Besides the public API, the CLI uses
`GET /api/v1/cli/config` (unauthenticated: the identity provider's address, the audience and the scopes, so a user
only needs to know this server's address) and `GET /api/v1/orgs/{org}/service-envs/{id}/logs` (the running
container's output, streamed from its host's agent as one JSON object per line).
The end-to-end tests of the command are in `tests/integration/deploy/cli_test.go`: they build the binary and run
it against a real control plane.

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

The dashboard is served by the same process when `CP_WEB_DIR` names its build (`cd ../web && npm run build`, then
`CP_WEB_DIR=../web/dist`): one origin for the pages, the API, the shell WebSockets and the sign-in cookies. Files under
`assets/` are cached for good (their names change with their content), any other path that is not a file is a page of
the application and gets `index.html`, and the control plane's own paths (`/api/`, `/auth/`, `/blob/`, ...) never do.
In development, `npm run dev` in `web/` proxies the same paths, WebSockets included, to the api role (`web/README.md`).

### Signing in and the API

- **Browser:** the dashboard's own pages (`/login`, `/signup`, password reset) post to `/api/v1/auth/*`, which
  forwards to transform-identity's account API and, on a correct password, sets a session cookie. The browser never
  holds an identity token. `GET /auth/login` leads to `/login` (with `CP_HOSTED_LOGIN=true` it instead runs an
  authorization-code + PKCE login on identity's page). `GET /api/v1/me` returns the user, their organizations and the CSRF
  token to send as `X-CSRF-Token` on `POST/PATCH/DELETE`.
- **Scripts and the CLI:** `Authorization: Bearer <identity access token>` (must have audience
  `CP_IDENTITY_AUDIENCES` and the `api:full` scope) or an identity API key (`Authorization: Bearer
  tr_...` or `X-API-Key`). An access token for this audience is requested with `resource=<audience>`.
- **Personal access tokens** (`/api/v1/me/tokens`, the dashboard's Account › Tokens): `Authorization: Bearer trf_pat_...`, made
  with a sign-in (a token cannot mint another or delete the account), shown once and stored as a SHA-256 hash. A token stands for
  its owner like an API key, everywhere or in one team only (other teams answer 404), until it expires or is revoked.
  `transform login --token` reads one from standard input.
- **Invitations:** adding a member by an e-mail nobody has signed in with still answers 404, and records an invitation (and
  mails it). After that person signs in with the address they see it under `/api/v1/me/invites` and accept or decline it.
- **Deleting an account** (`DELETE /api/v1/me`) disables it here for good, since the login itself belongs to transform-identity:
  sessions, tokens and the GitHub link go, it leaves every shared team, and a team it alone owns with other members must be
  handed over first.
- **Deleting a project or a team** (`POST .../projects/{id}/delete`, admin, confirmed with the repository's name;
  `POST .../delete`, owner, confirmed with the slug; a paid plan is canceled first) marks it, so it is gone for the API and
  the routers at once. The `deletions` task then cancels what was about to deploy, removes the containers and sandboxes,
  has the disks deleted from their hosts (waiting up to a day for a host that is away), deletes build and runtime log
  files, static sites, blob store objects and archives from object storage and the rows that have no foreign keys (logs,
  metrics, request log, spans, vitals), and last the rows themselves. Registry images are left to the registry's garbage
  collection. A team's slug is free again once it is deleted.
- The API is described by [api/openapi.yaml](api/openapi.yaml) (readable: [api/API_REFERENCE.md](api/API_REFERENCE.md)); errors are RFC 9457 problem+json. Every operation is generated and served, and each declares the least role that may call it (`x-min-role`): `tests/unit/api/contract_test.go` keeps the spec so, and the RBAC matrix (`tests/integration/api/rbac_matrix_test.go`) calls every operation of an organization as each role below its own (refused, 403 `insufficient_role`) and as its own (not refused). `tests/integration/api/dashboard_test.go` serves the dashboard's build from this server and
  opens every page in Chromium, failing on any request the server does not know or refuses as malformed (it needs
  `npm run build` in `web/`, Node and Playwright, and is skipped without them).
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

Edge routers report request counts with a token of their own: `transform-cp edges add edge-1` prints it once (only a hash
is kept), `edges list` shows each router and its last report, `edges revoke edge-1` refuses it at once. The reply to each
report says how many routers are alive, so that each takes its share of an organization's plan limit
(`edge_requests_per_sec`, shown by `transform plan`).

Several replicas can run against one database. Each host's session lives on exactly one replica; the others
reach it through the peer API (`CP_PEER_ADDR`, `CP_PEER_ADVERTISE`, `CP_PEER_TOKEN`): keep it on a private
network or give it an https advertise URL. A replica that dies is noticed by the others within about a minute
(its sessions stop refreshing), and the hosts it held go offline until they reconnect.

Commands are rows in `agent_commands` (a durable outbox): `Gateway.Submit` stores one and wakes the holder; it is
sent when the host is connected, resent after a reconnect if the agent never accepted it, and marked
**interrupted** (never silently retried) if the connection broke while the agent was running it. Payloads are
sealed at rest because deploys carry secret values, and erased when the command finishes. Admin API:
`GET /api/v1/hosts`, `GET /api/v1/hosts/{id}`, `POST .../disable|enable` (platform admins only).

### Build workers and the registry

Builds run in the **worker** role (`transform-cp worker`), on machines that have Docker and nothing else
you care about. A build is claimed by one worker, so any number of workers can share a database. For each
build the worker fetches exactly the pushed commit (no history, no `.git`), starts a throwaway **rootless
BuildKit container**, builds, takes the result out of it, destroys it, and pushes the image itself.

What limits a build: CPU, memory (swap included), process count, a size-limited scratch disk, a time limit,
and caps on the source, the image, a static site and the log (all `CP_BUILD_*`). A build's network is the
public internet and nothing else: the helper that starts the container adds routes that refuse every private,
loopback, link-local (cloud metadata) and reserved range **and the host itself** before any build step runs, and
the build has no way to undo them. Builders cannot reach each other, have no host mounts, no Docker socket, no
registry credentials, and no GitHub token (the worker uses those; the build gets files).

**Two sandboxes** (`CP_BUILD_SANDBOX`). `docker` (the default) is the rootless BuildKit container above. `firecracker` runs
each build's BuildKit as root inside a **Firecracker microVM**, with its own kernel: the worker starts a throwaway runner
container (no capabilities, unprivileged, a read-only root, only `/dev/kvm` and `/dev/net/tun`), closes its network the
same way, and the VM boots in about a second. BuildKit's client reaches the VM over vsock; source and results travel
through the same BuildKit session as before. The workers need `/dev/kvm` and the image from `make microvm-image`
(Firecracker and the guest kernel, both pinned by checksum, in `deploy/microvm/`); the runbook has the steps. The whole
builder suite (images, static sites, limits, every egress route class, the janitor) runs against both: `make test-builders`.

```bash
transform-cp registry init --dir /etc/transform-cp/registry --realm https://cp.example.com/registry/token
# put the printed `auth.token` block in the registry's config, then:
export CP_REGISTRY_ADDR=registry.internal:5000 CP_REGISTRY_KEY_DIR=/etc/transform-cp/registry   # api role
export CP_REGISTRY_ADDR=registry.internal:5000 CP_BLOB_DIR=/var/lib/transform-cp/blobs         # worker role
transform-cp worker
```

The registry is the stock `registry:3`, which trusts only tokens signed by the control plane. The control
plane hands out short-lived **tickets**: a worker's lets it push to its organization's repositories and nothing
else; a deploy host's (Phase 6) lets it pull one service's repository. The token endpoint is
`/registry/token` on the api role; its URL must use a host name, not a private IP address (the registry
client library refuses those). Static sites and finished build logs go to object storage (`CP_BLOB_DIR`, or an
S3 bucket with `CP_S3_*`); without it logs stay in the database and static builds are refused.

API: `GET /api/v1/orgs/{org}/services/{service_id}/builds`, `GET .../builds/{id}`, `POST .../builds/{id}/cancel`
(developer), and `GET .../builds/{id}/logs`, which is one JSON object per line, or with
`Accept: text/event-stream` a live feed (resumable with `Last-Event-ID`). The worker needs the `docker` command and
access to the Docker socket, which is root on that machine: run it on a dedicated builder host.

### Deploying and secrets

When a build succeeds (or a push decides a service needs no build, only a redeploy) the control plane
plans a **deployment**, and a River job carries it out: it picks a host, allocates the host port, sends
`DeployContainer` or `DeployStaticSite` to that host's agent through the command outbox, follows the agent's
progress, and records the result. The job survives restarts: every step is recorded first, and a command
already sent is found again, not sent twice. The agent rolls back by itself when a new container is
unhealthy, so a failed deployment leaves what runs, and what the control plane says runs, unchanged.

- **One at a time, newest wins.** A service environment has at most one deployment in progress. A newer push
  replaces deployments still waiting, and a build that finishes late for an older push is recorded as
  superseded, never deployed over a newer one. An identical release (same image, same runtime spec, same
  variables) is **skipped** unless forced.
- **Placement.** A host must be online and carry every label of the environment's `host_selector`
  (`PATCH /api/v1/orgs/{org}/projects/{id}/environments/{env_id}`, admin), and have room: reserved CPU within
  its CPU count, reserved memory within 90% of its memory (a service reserves its `run.resources`, or
  0.25 CPU / 256 MiB). Among those, the host that already runs the service wins (so a redeploy never moves it for
  nothing), then the least utilized, then the one with the fewest apps. With no fit, the deployment waits
  `CP_DEPLOY_QUEUE_TIMEOUT` and then fails saying what was missing. A host's labels, CPU count, memory and
  private address are set by a platform admin for now: `PATCH /api/v1/hosts/{id}/settings` (the agent will report
  them itself later). If a service has to move, the old host is told to stop and remove its container once the
  new one is healthy.
- **Instances.** A service can run several copies (`run.instances`, or `transform scale`), each its own container named `s-<id>` (the first) and `s-<id>-N`, with its own host port, spread over the hosts that qualify. A new release replaces them one at a time: an instance is taken out of the router's rotation, replaced and put back before the next is touched, and a failure stops the rollout there. Scaling adds or removes instances and does not restart the others. A size (`run.instance_type`, from `CP_INSTANCE_TYPES`) sets each instance's CPU and memory; the plan limits both.
- **Ports.** Each deployment gets a host port in `CP_PORT_MIN`..`CP_PORT_MAX` (20000..29999), allocated under a
  lock so two deployments never get one port. The container sees `PORT=<its container port>`, plus
  `TRANSFORM_SERVICE`, `TRANSFORM_ENVIRONMENT` and `TRANSFORM_COMMIT`; those names and `PORT` cannot be set by users.
  Without a `run.health` block a service with a port gets a TCP check on its host port.
- **Environment variables and secrets.** `GET`/`PATCH /api/v1/orgs/{org}/service-envs/{id}/env`
  (`{"set":[{"key","value","secret"}],"unset":[...]}`, developer). Secret values are **write-only**: they are
  never returned, logged, audited (only key names are) or kept in the clear anywhere; the agent redacts them from
  container logs and the control plane again from messages and log tails it stores. A secret declared in
  `transform.yaml` (`run.secrets`) but not set fails the deployment before anything is sent. Changing variables
  makes a new release and redeploys the current build with no rebuild. One request may set and remove up to 200
  variables (a service environment holds at most 200): that is one new version and one redeploy, so importing a `.env`
  file is one request. `deployed_version` in the response is the version the running deployment was started with.
- **Shell.** `POST .../service-envs/{id}/shell-tickets` (developer, and the plan must include `shell`) returns a ticket good for
  one connection within 30 seconds from the same login; `GET .../service-envs/{id}/shell?ticket=` upgrades to a
  WebSocket (subprotocol `transform.shell.v1`, described on the ticket operation in `api/openapi.yaml`) that carries
  standard input, output, resizes and the exit status to a command run in the instance's container. The role, the plan
  and where the instance runs are checked again when the connection opens, and a browser's `Origin` must be this
  installation's. Opening and closing a shell are recorded as events and audit entries (who, which instance, how long,
  how it ended); what was typed or printed is never stored or logged. It needs the host's agent to advertise `exec`.
  The connection reaches a host held by another replica through the peer API.
- **Disk.** A service can have a persistent disk (`run.disk` in `transform.yaml`, or the settings `run.disk.mount_path` and `run.disk.size`; the plan must include disks and caps their size). It is a volume on the host
  the service runs on, which therefore cannot move: if that host is away the service waits for it, and says so. `GET .../service-envs/{id}/disk` shows it (size, what it holds, the host, when its data goes if it was detached).
  Detaching, or deleting the service, keeps the data for `CP_DISK_RETENTION` (attach again to get it back); `DELETE .../disk` (admin) deletes it at once. The size is a soft limit: the host measures usage, and the service's history
  gets `disk.nearly_full` (80%) and `disk.full` (100%). It needs the host's agent to advertise `volumes`.
- **Connect.** `GET /api/v1/orgs/{org}/service-envs/{id}/connect` (viewer) gives a service's address, port and protocol, its
  domains with the DNS records still to create, its deploy hooks (developers and above) and commands to copy. Addresses
  between services are not offered: the hosts share no private network (see `PLAN.md`, Phase 16).
- **Manual deploys.** `POST .../projects/{id}/deploy` resolves the branch head again and forces every service
  through (developer); `POST .../service-envs/{id}/deployments` redeploys the current build, or with `build_id`
  rolls back to an earlier successful build of that service without rebuilding; `POST .../deployments/{id}/cancel`
  stops a deployment that waits or runs. `GET .../deployments/{id}` shows its events and each host's result,
  including the container's last log lines on failure.
- **GitHub.** With the App's `deployments: write` permission each deployment is also a GitHub deployment
  (`in_progress`, `success`, `failure`, `inactive`). This is best effort and never holds a deployment up.

**Encryption.** Values are sealed with AES-256-GCM under a per-organization data key, which is itself stored
wrapped by a key from `CP_SECRETS_KEYS` (the first key wraps, any listed key unwraps). Ciphertexts are bound to
their organization, service environment and variable name, so a copied row does not open elsewhere. Without
`CP_SECRETS_KEYS` the variable endpoints answer 503 and nothing is stored.

```bash
transform-cp secrets keygen --id 2026-01          # prints: 2026-01:<base64 of 32 random bytes>
export CP_SECRETS_KEYS=2026-01:...                  # api role (and keep a copy somewhere safe: losing it loses every secret)
# rotate: generate a new key, put it FIRST in the list, restart, then
transform-cp secrets rewrap                         # moves every organization's data key to the new key
# when it reports 0 left, drop the old key from the list
```

Static sites are uploaded to `CP_SITES_BUCKET` under `<CP_SITES_PREFIX>/<org id>/<service env id>` (the bucket and
region default to the object storage above, so this needs S3: the directory store cannot presign downloads for the agent).

**Isolation on the host.** Every container is limited (the service's `run.resources`, else 0.25 CPU and 256 MiB;
processes: `CP_CONTAINER_PIDS`, default 1024; no swap), runs with `no-new-privileges` and without `NET_RAW`, `MKNOD`,
`SYS_CHROOT`, `AUDIT_WRITE` and `SETFCAP`, and joins a Docker network of its organization only, so one
organization's containers cannot reach another's. Its port is published on the host's **private address** and
nowhere else (`127.0.0.1` if the host has none), so only the edge router can reach it. A host tells the control plane
its CPU count, memory, private address and labels when it connects (the agent's `--private-ip` / `--labels`); a
platform admin can set any of these by hand with `PATCH /api/v1/hosts/{id}/settings` and then they stay set (setting a
value to `0` or `""` gives it back to the host; `overrides` in the host's JSON lists what is set by hand). Keep
containers away from the host itself, the private network and cloud metadata with the host's firewall: the agent
does not manage it.

A deployment interrupted by a lost connection is reported failed and not retried on its own; the next push or a
manual deploy tries again.

### The edge router and domains

`transform-cp edge` is the public front door: it routes `Host` names to services and serves static sites. It only
reads the database (it needs `CP_DATABASE_URL`, and `CP_S3_*` for static sites; give it read-only storage
credentials), so run as many as you like, on machines that can reach the hosts' private addresses. It needs
`CP_EDGE_DOMAIN`, the platform domain.

```sh
CP_EDGE_DOMAIN=apps.example.com CP_EDGE_TLS=acme CP_EDGE_HTTPS_ADDR=:443 CP_EDGE_HTTP_ADDR=:80 \
  CP_EDGE_ACME_EMAIL=ops@example.com CP_EDGE_ACME_AGREE=true \
  CP_EDGE_DNS_PROVIDER=cloudflare CP_EDGE_DNS_TOKEN=... transform-cp edge
```

**Names.** After a service environment's first successful deployment it gets one platform name, kept for good:
`<service>-<org>.<domain>` for the environment on the project's default branch, `<service>-<env>-<org>.<domain>` for
the others (shortened with a hash to fit a 63-character label; if somebody holds the name already, the first six
characters of the service environment's id are added). The api role assigns names (and backfills any that are
missing); the edge role never writes. A name is served while its service environment has a succeeded current
deployment: a failed deployment does not remove a working service, and a service that never ran has no route.

**Custom domains** (`/api/v1/orgs/{org}/service-envs/{id}/domains`, admins; everybody in the organization can list):
`POST {"hostname": "app.customer.com"}` answers with what to publish: a `CNAME` to `cname_target` (default
`edge.<domain>`) and a TXT record `_transform-challenge.<hostname>` = `transform-verify=<token>`. Once DNS has it,
`POST .../domains/{id}/verify` checks it; from then on the router serves the name within a second (routes are
pushed by Postgres `LISTEN/NOTIFY`, and every `CP_EDGE_RELOAD_INTERVAL` the router reloads everything anyway, so a lost
notification heals itself). A hostname can be *claimed* by several organizations but *verified* by only one, so
claiming somebody else's name locks nobody out. Names under the platform domain, IP addresses, single labels and
reserved suffixes (`.local`, `.internal`, ...) cannot be claimed; a service environment may have 10.

**TLS** (`CP_EDGE_TLS`): `off` (plain http: development, or behind a load balancer that terminates TLS; refused in
production), `files` (one certificate, usually a wildcard for the platform domain, re-read when the files change) or
`acme` (certmagic). With `acme`, platform names share one wildcard certificate from DNS-01 (`cloudflare` is the only
DNS provider so far; without a provider each platform name gets its own HTTP-01/TLS-ALPN certificate), and custom
domains get theirs on first use, **only if the name is in the router's current route table**: nobody can make the
router ask a CA for a name that is not served. Plain-http requests for served names are redirected (308) to https;
others get 404.

**Proxy.** The application sees the original `Host`, `X-Forwarded-For/Host/Proto` (set from the connection;
a client's own values are dropped unless `CP_EDGE_TRUST_FORWARDED=true`, for a trusted load balancer) and an
`X-Request-Id` (a client's is kept only if it is 8–64 of `A-Za-z0-9._-`, else one is made; it is also returned).
Websockets and streaming work. Passive health checking: five connection failures in a row to an upstream open its
breaker for 5 s (clients get an immediate 503 with `Retry-After`), then one request tests it; slow answers (504) and
clients that leave do not count. One access-log line per request (path without query string, no headers, cookies
or bodies). `CP_EDGE_METRICS_ADDR` serves `/healthz`, `/readyz` (routes loaded recently) and `/metrics`.

**Static sites** are read from the S3 prefix the agent was told to publish to (`sites/<org id>/<service env id>/`):
`/` → `index.html`, `/a` → `a` or `a/index.html`, a `404.html` of the site is used for missing files, ranges and
`ETag`/`304` work, only GET/HEAD are allowed, and `..`/backslash paths and the agent's `.transform-manifest.json` are
never served.

Known limits: custom domains are verified once and not re-checked (if the DNS record is later removed or the domain
expires, the name keeps routing until an admin deletes it); a name verified by one organization can move to another
only after the first deletes it; `files` mode serves one certificate (custom domains need `acme` mode or a TLS
terminator in front); there is no rate limiting yet (Phase 11); each route has one upstream (no replicas or load
balancing); issuing from a real CA is not covered by the tests (they use a fake issuer that signs with a test CA).

### Plans and the timeline

Every organization is on a **plan**: `hobby` (shown as Hobby), `team` (shown as Pro) or `scale` (Scale), the
catalogue the dashboard and its pricing page are built on (`00027_plan_catalog.sql`; rows of the `plans` table holding
limits and feature flags). A platform administrator changes it with `PUT /api/v1/orgs/{org}/plan`.
`GET /api/v1/orgs/{org}/plan` and `GET /api/v1/orgs/{org}/platform-limits` are what a client reads to decide what to
offer, and `GET /api/v1/orgs/{org}/usage` counts what the limits cap (the Usage page's meters). A write the plan does not
allow is refused with `402 plan_required` naming the plan that does; an operation whose contract says so answers a count at
its limit with `409 plan_limit`. Instance sizes are `nano`, `small`, `medium` and `large` in `internal/compute` (override
with `CP_INSTANCE_TYPES`); the first catalogue's names (`free`, `starter`, `standard`, `pro`) are still read as aliases, so
an older `transform.yaml` keeps working.

**Billing** (`internal/billing`): prices are plan data (`plans.price_cents`, `annual_price_cents`; Pro $12, Scale $49 a month,
two months free yearly). `CP_BILLING_PROVIDER=manual` (the default) applies a checkout at once and charges nothing: invoices are
issued as *open* for the operator to collect by other means. `CP_BILLING_PROVIDER=external` sends the browser to
`CP_BILLING_CHECKOUT_URL` and `CP_BILLING_PORTAL_URL` (templates filled with `{org}`, `{plan}`, `{interval}`, `{email}`, `{return}`)
and applies the result from `POST /webhooks/billing`, signed with `CP_BILLING_WEBHOOK_SECRET` (`X-Transform-Billing-Signature:
sha256=<hex HMAC>`; events `checkout.completed`, `subscription.canceled`, `card.updated`); no card data reaches the platform.
Spend is usage beyond the plan priced by `CP_BILLING_RATES` (JSON: `requests_per_million_cents`, `egress_gb_cents`,
`build_minute_cents`; none by default, so spend is zero). A spend limit sends its alerts and, when asked, pauses the team: its sites
answer 503 until the limit is raised, removed, or a new month starts; billing itself stays writable. Invoice PDFs are rendered by the
control plane (`CP_BILLING_ISSUER` is the name printed on them). Teams near a plan limit (80%) are told once a day (`usage.threshold`
webhook and mail).

The **timeline** (`service_events`, `internal/events`) records what happened to services, in the same
transaction as the change. Today: deployments starting, succeeding, failing, being canceled or skipped,
and plan changes. `GET /api/v1/orgs/{org}/events` lists it (filters: project, service environment,
kind) or follows it live; a client that reconnects with `Last-Event-ID` (or `?after=`) gets exactly what
it missed. New event kinds are registered in `internal/events` and in the OpenAPI enum; a test keeps the
two equal.

### Hardening and operations

- **Rate limits** (`internal/ratelimit`, `internal/api/ratelimit.go`): four classes, each a token bucket per key.
  `anon` and `auth_fail` are per client address, `api` and `heavy` per user. A refused request is `429 rate_limited`
  with `Retry-After`, counted in `cp_rate_limited_total{class}`. Limits live in each process unless `CP_REDIS_URL` is set,
  which shares the buckets between api replicas through Redis (an atomic script; if Redis fails, requests are allowed under
  the process's own limit and `cp_rate_limit_store_errors_total` counts it).
- **Quotas beyond the plan's basics:** the plan also limits **builds per day** and **custom domains** per organization
  (`builds_per_day`, `max_domains`); a push whose build is over the quota is recorded as a decision of outcome `error`
  with the reason, not dropped silently. `CP_MAX_OWNED_ORGS` and `CP_MAX_DEPLOY_HOOKS` cap the rest.
- **Organization suspension:** `transform org suspend <slug> --reason TEXT` (platform administrators) takes an organization offline:
  its sites answer 503, nothing in it can be changed or started (`403 org_suspended`, with the reason), queued builds end, open shells
  close. Containers keep running, so `transform org resume <slug>` restores it at once. `transform org [slug]` shows the state.
- **Retention:** the timeline and deployment history are kept for the plan's `event_retention_days` (Hobby 7, Pro 30, Scale 90), the
  audit log for `CP_AUDIT_RETENTION` (400 days), hosts' events for `CP_HOST_EVENT_RETENTION` (90 days). Older rows are written to object
  storage (`archive/<org>/<table>/...`, gzipped JSON lines) and then deleted, hourly; with no object storage nothing is deleted unless
  `CP_RETENTION_WITHOUT_ARCHIVE=true`. `transform-cp archive get --table T --org SLUG --from DATE` reads them back.
- **Request log** (`internal/requestlog`): with `CP_EDGE_INGEST_URL` and a token, each router also reports every request it serves
  for a tenant (`CP_EDGE_REQUEST_LOG`, on by default) to `POST /internal/edge/requests`; records are kept by day and thinned after
  `CP_REQUEST_LOG_RAW_DAYS` (2) to `CP_REQUEST_LOG_SAMPLE_PER_HOUR` (360) per service and hour, with weights that keep every sum exact, until
  the plan's `metrics_retention_days`. It feeds the edge and observability summaries, firewall traffic, the CDN overview and web analytics. The
  router has no address database: behind a trusted balancer (`CP_EDGE_TRUST_FORWARDED`) it reads the country and network a fronting proxy wrote
  (`CP_EDGE_GEO_COUNTRY_HEADER`, `CP_EDGE_GEO_ASN_HEADER`, `CP_EDGE_GEO_AS_NAME_HEADER`); otherwise they are unknown. Bots are named from an
  embedded user-agent table and verified only from published address ranges built in.
- **Background tasks** (`internal/background`): the platform areas' periodic work (alert checks, webhook deliveries,
  idle services going to sleep, expired sandboxes, usage roll-ups) runs as plain loops, one per task, each under a Postgres
  advisory lock so one api replica runs a task at a time. They need no job queue (River runs only with GitHub configured).
  Tests call `App.Background.RunOnce(name)` instead of waiting for a ticker.
- **Webhook outbox and mail:** events that webhooks may deliver are written to `webhook_outbox` in the transaction of the change
  (the timeline kinds webhooks share are copied by `events.Record`; owners of the other kinds call `webhooks.Emit`). Mail is written
  to `mail_outbox` the same way (`notify.Queue`) and sent every 30 s when `CP_SMTP_ADDR` (with `CP_SMTP_FROM`, and
  `CP_SMTP_USERNAME`/`CP_SMTP_PASSWORD` for authentication) is set; without it the outbox and the log are the record.
- **Outgoing webhooks** (`internal/webhooks`, `handlers_webhooks.go`, `webhook_tasks.go`): up to 10 per team, https only. Every
  5 s the `webhook-dispatch` task turns new outbox events into one delivery per enabled webhook that listens to the kind and
  existed when it happened, and queues the mail members asked for (a failed deployment, a fired alert); then it sends what is
  due, 8 at a time, each signed `X-Transform-Signature: sha256=<hex HMAC-SHA256 of the body>` under the webhook's
  `whsec_` secret (sealed with the team's data key, so `CP_SECRETS_KEYS` is needed). A failure is retried after 1 m, 5 m,
  30 m and 2 h, then given up; a test ping is sent once, at once. Deliveries dial the destination directly (not through
  `HTTP(S)_PROXY`), follow no redirect, and refuse any address that is not public (loopback, private, link-local and cloud
  metadata, CGNAT, multicast) after resolution, unless `CP_WEBHOOK_ALLOW_PRIVATE=true` for a platform whose receivers are
  internal. `CP_WEBHOOK_TIMEOUT` bounds one delivery (10 s); `CP_WEBHOOK_CA_FILE` adds certificate authorities. Finished
  deliveries are kept 30 days and dispatched outbox events 7 (`webhook-prune`).
- **Deployment protection** (`internal/protection`, `handlers_protection.go`, the router's `ProtectionStage`): a team (owner) or a
  project (admin) keeps non-production deployments to its members or behind a shared password; production is never
  affected. Passwords are kept as argon2id hashes that the routers check. The routers and the api share a random key,
  made once in `platform_keys`, that signs the visitor's cookie (12 hours, bound to the hostname and to the password or
  link key that admitted them, so a new password or turning links off turns those visitors away). Members-only sends the
  browser to `GET /protection/authorize` on the api (set `CP_EDGE_API_ORIGIN` on the routers to its public origin), which
  checks the dashboard session and membership and sends it back with a two-minute token. Shareable links are minted by
  `transform protection link <host>` (`createProtectionLink`, an operation the dashboard does not call) and last up to
  30 days. The password form allows 10 tries a minute per client and hostname on each router.
- **Firewall** (`internal/firewall`, `handlers_firewall.go`, the router's `FirewallStage`): each service environment has a live
  configuration and a draft that developers edit and admins publish (each change goes into the firewall's audit log in the
  dashboard's sentences). Routers decide in the dashboard's Execution Order: system bypasses (which also skip the per-client
  limit), Attack Mode, IP blocks (IPv4, as the dashboard), persistent actions, custom rules top to bottom, bot management,
  the Known Bad Bots ruleset. A challenge is a browser check: a page whose script (no outside code) finds a 16-bit SHA-256
  proof of work, after which a cookie signed with the edge key lets that client through for an hour; clients without
  JavaScript stay challenged. Rate limits count in fixed windows on each router, the limit split between the live routers;
  one that keeps a client out reports it (`POST /internal/edge/firewall`), and every router enforces it until it ends or
  is removed in the dashboard. Traffic and bots are read from the request log. Audit entries and persistent actions are
  kept 90 days (`firewall-prune`).
- **CDN** (`internal/cdn`, `handlers_cdn.go`, the router's redirect, routing and cache stages): redirects (the first match
  wins; case-insensitive unless asked) and routing rules (top to bottom; rewrite, redirect and status end the chain; header
  and query changes; `:name` and `*` from path patterns fill destinations) apply at once, without a deploy. A rewrite to
  an absolute address is fetched by the router from public addresses only, without the visitor's cookies. Each router
  keeps an edge cache in memory (`CP_EDGE_CACHE_MB`, default 256; 0 turns it off): a 200 to a GET without credentials,
  kept for `CDN-Cache-Control: max-age` or `Cache-Control: s-maxage` (a plain `max-age` is for browsers), never with a
  cookie or a `Vary` other than `Accept-Encoding`, at most 4 MiB. `Cache-Tag` names tags to purge by and is not sent on.
  Purges (tags, path prefixes, everything) are rows that every router applies on its next reload; the static origin is
  object storage, so purging it empties what routers kept of the site. The overview is read from the request log.
- **Observability queries, notebooks and alerts** (`requestlog.Run`, `handlers_observability.go`): the Query page's metrics
  (requests, 5xx, response time, bytes in and out, cache hits) with their aggregations, broken down by up to three
  dimensions and filtered by the shared condition language, over the request log, at most 50 rows. Without Observability
  Plus a team runs the read-only default (by service, no filter) over 12 hours at most. The `alerts` task checks every
  alert each minute over its window: turning firing records `alert.fired` (timeline, webhooks and the mail members asked
  for) and turning back records `alert.resolved` for webhooks. Regular expressions in filters are PostgreSQL's here.
- **Traces** (`internal/traces`, `handlers_traces.go`): apps export spans over OTLP/HTTP (protobuf or JSON, gzip allowed) to
  `POST /otlp/v1/traces` with the service environment's token from its tracing config (`otlp_` + its id + a MAC under the
  platform's tracing key, so nothing is stored to check it). `CP_OTLP_ENDPOINT` changes the address apps are told, for a
  platform that fronts it elsewhere. Spans are kept in `spans` for the plan's metrics retention (`spans-prune`); newer
  HTTP attribute names are copied to the ones the Traces page reads. The page's search grammar and facets are the
  dashboard's; a list reads the window's newest 20,000 spans.
- **Web Analytics and Speed Insights** (`requestlog.Analytics`, `internal/webstats`, `handlers_webstats.go`): Analytics is
  computed from the request log, with no script: a page view is a successful GET for a page (not a file) from a browser
  that is not a bot; a visitor is an address with its browser; a session is a visitor's day and a bounce a session of
  one view. Speed Insights needs `<script defer src="/_transform/insights.js"></script>` on the page: the routers serve
  that script on a service whose Speed Insights is on, and take its reports at `/_transform/vitals` (FCP, LCP, INP, CLS
  and TTFB from PerformanceObserver, sent when the page is hidden), which reach the control plane with the next telemetry
  flush (`POST /internal/edge/vitals`). Scores and the Real Experience Score are the dashboard's; a report without a
  metric leaves its weight to the others. Only what happened after each was turned on is counted; reports expire with
  the plan's metrics retention (`vitals-prune`).
- **Sleep and wake** (`internal/api/sleep.go`, the router's `SleepStage`): every minute the `sleep` task pauses each
  running container service idle past its `run.sleep.after` (busy means a request the routers counted, its deployment,
  or its last wake), unless `run.sleep.enabled` is off, which needs a plan with always-on; the plan caps the wait. Its
  hosts pause the containers (memory kept, port kept) and the routers keep its names. The next request is held at the
  router (30 s at most), which asks the control plane (`POST /internal/edge/wake` with `"wait": true`; one ask in
  flight per service, shared by the requests that arrive meanwhile); `Wake` resumes every instance, waits for the hosts'
  answers (`Gateway.Await`, woken by the answer itself), records the wake (`service_wakes`: the wake series and the
  24-hour numbers) and answers the router, which sends the held requests on at once without waiting for its next route
  reload. Wake asks have their own rate limit per router (1,200 a minute, burst 100). `wakeServiceEnv` does the same on
  demand. `TestWakeBenchmark` (`DOCKER_TESTS=1`, `WAKE_BENCH_N`, `WAKE_BENCH_OUT`) times what a sleeping service costs its
  next request through the real router, control plane, agent and Docker: p50 20.8 ms, p95 27.1 ms over 200 wakes on a
  4-CPU development container (it was 302 ms before Phase 44). `service.sleeping` and `service.woke` reach
  webhooks. Long-lived connections that the routers do not see as requests do not keep a service awake.
- **Blob stores** (`handlers_blobstores.go`, `blob_dataplane.go`): an organization's object storage. The bytes are in the
  platform's object storage (`CP_BLOB_*`) under `blob-stores/<store id>/`; the database keeps the index, credentials and
  hourly usage, counted against the plan's monthly operations and transfer. `CP_BLOB_REGIONS` (`id=Label;…`) lists the
  regions offered (labels: every store shares the one storage). Connecting a store to a project writes `<PREFIX>_STORE_ID`
  and a secret token (and, for admins, the S3 trio) into its services' variables, as secrets sealed by the vault; renaming
  moves them, disconnecting removes them and revokes what the connection made, rotation replaces tokens (the old ones may
  stay valid up to 30 days). The data plane is `/blob/v1/{store}/{path}` (Bearer `trf_blob_rw_…`/`trf_blob_ro_…`; a public
  store is readable without one) and an S3-compatible API (SigV4 in the header, path style; `aws-chunked` bodies decoded
  without checking chunk signatures, so use TLS) at `/s3` or at the root of `CP_BLOB_S3_HOST`. `CP_BLOB_PUBLIC_URL`
  changes the address objects are shown at. `putBlob` stores a file sent as `application/octet-stream` (what the dashboard
  sends: the bytes, named by `?pathname=` and typed by `?content_type=`), streamed to storage without being validated in
  memory and up to the blob size limit rather than `CP_MAX_BODY_BYTES`; its JSON form records an object without bytes.
  Requests that carry a blob (this one, `/blob/v1` and the S3 API) may take `CP_BLOB_UPLOAD_TIMEOUT` to arrive instead
  of the server's 30-second read timeout.
- **Sandboxes** (`internal/sandbox`, `handlers_sandboxes.go`): short-lived hardened containers for code nobody has
  reviewed. `sandbox.Runtime` places one on a host with room (its size is reserved like a service's, and services count
  it), publishes its ports on host ports from the services' range, and asks the host's agent for a container named
  `x-<id>`, which the agent hardens: every capability dropped but eight (chown, dac_override, fowner, fsetid, kill,
  setgid, setuid, net_bind_service), `no-new-privileges`, an init, the organization's sandbox network (not its services'),
  and `AGENT_SANDBOX_RUNTIME` (gVisor's `runsc`, say) where the host has one. The container only waits; commands and
  shells come in through exec, in `/workspace`, with the sandbox's variables (secrets sealed by the vault, opened per
  command), and a repository is cloned there with them once it starts. Its ports are served by the routers at
  `<id>-<port>.<CP_SANDBOX_DOMAIN>` (with a wildcard certificate when the routers use DNS-01). Snapshots are the
  container's filesystem pushed to the platform registry (`<org>/sandbox-snapshots:<id>`) and pulled with a ticket by
  a sandbox that starts from one; deleting a snapshot drops its record, and the registry's garbage collection frees the
  image. The `sandboxes` task stops sandboxes whose time is up and finishes starts and snapshots that the replica that
  asked for them did not; usage (CPU seconds, transfer) comes from the hosts' metrics reports. The plan sets how many may
  run at once and for how long.
- **Queue gauges** (`internal/opsmetrics`): `cp_builds`, `cp_deployments`, `cp_hosts`, `cp_jobs`, the age of the oldest
  waiting build, deployment and agent command, and the database pool, read from the database every 10 s at most.
- **Metrics, alerts and dashboards:** `deploy/observability/` (Prometheus scrape config, 21 alert rules with their own
  tests, a Grafana dashboard). `docker compose -f deploy/compose.dev.yaml --profile observability up` starts them locally.
- **Backups:** `deploy/backup/backup.sh`, `restore-check.sh` and `restore.sh` (tested against a real PostgreSQL).
- **Documents:** [`docs/threat-model.md`](docs/threat-model.md) says what is defended and what is not (including the shell,
  deploy hooks, log ingestion and the edge metrics path); [`docs/runbook.md`](docs/runbook.md) says how to run it, back it up,
  rotate its keys, and what to do for each alert. Tests keep both honest: every setting they name must exist, every metric
  the alerts and dashboard read must be declared in the code, and every alert needs a runbook section.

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
| `CP_IDENTITY_API_URL` | the issuer | where the dashboard's sign-in pages reach identity's account API. Set a private address that skips the public gateway: every sign-in arrives from the api's own address, which a per-address limit there would throttle |
| `CP_IDENTITY_APP` | `deploy` | the name identity knows this dashboard by; identity's `APP_LINK_URLS` must map it to the dashboard's address, or its emails link elsewhere |
| `CP_HOSTED_LOGIN` | `false` | send `/auth/login` to identity's own sign-in page instead of the dashboard's (for installs that do not serve the dashboard) |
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
| `CP_WEB_DIR` | unset | the built dashboard (`web/dist`) to serve at every path the API does not use; unset serves none |
| `CP_AGENT_ADDR` | unset | the gateway's gRPC listen address; unset turns the gateway off |
| `CP_AGENT_CA_DIR` | required with the above | made by `transform-cp ca init`; the CA key must be mode 0600 |
| `CP_AGENT_HEARTBEAT_TIMEOUT` / `_HELLO_TIMEOUT` | `45s` / `10s` | silence that ends a session / time allowed to say Hello |
| `CP_PEER_ADDR` / `_ADVERTISE` / `_TOKEN` | unset | peer API for multi-replica; token is 32+ characters |
| `CP_REGISTRY_ADDR` | unset | host:port of the registry, as workers and deploy hosts reach it (required by the worker) |
| `CP_REGISTRY_KEY_DIR` | unset | made by `registry init`; turns on `/registry/token` in the api role |
| `CP_REGISTRY_SERVICE` / `_ISSUER` | `transform-registry` / `transform-cp` | must equal the registry's `auth.token` settings |
| `CP_BLOB_UPLOAD_TIMEOUT` | `1h` | how long one request may take to send a blob (an upload through the dashboard or the API, `/blob/v1`, the S3 API) |
| `CP_BLOB_DIR` or `CP_S3_ENDPOINT`, `_BUCKET`, `_ACCESS_KEY`, `_SECRET_KEY`, `_REGION`, `_SECURE` | unset | object storage for static sites and archived logs |
| `CP_BUILD_CONCURRENCY` / `_ORG_CONCURRENCY` | `2` / `2` | builds one worker runs at once / one organization may run at once, over all workers |
| `CP_BUILD_CPUS`, `_MEMORY_MB`, `_DISK_MB`, `_PIDS`, `_TIMEOUT` | `2`, `6144`, `4096`, `2048`, `30m` | per build; scratch disk is memory-backed, so `DISK_MB` must not exceed `MEMORY_MB` |
| `CP_BUILD_MAX_SOURCE_MB`, `_MAX_IMAGE_MB`, `_MAX_ARTIFACT_MB`, `_LOG_MAX_KB` | `1024`, `4096`, `512`, `8192` | size caps |
| `CP_BUILD_SANDBOX` | `docker` | `docker` (a rootless BuildKit container per build) or `firecracker` (a microVM per build; needs `/dev/kvm` and the runner image from `make microvm-image`; runbook: "Choosing the build sandbox") |
| `CP_BUILD_VM_IMAGE` / `_VM_BOOT_TIMEOUT` | `transform-vmrunner:dev` / `90s` | the microVM runner image, and how long a VM may take to answer (`firecracker` only; `MEMORY_MB` must exceed `DISK_MB` by 512) |
| `CP_BUILD_IMAGE` / `_NETWORK` / `_DNS` / `_WORK_DIR` | `moby/buildkit:v0.35.2-rootless` / `cp-build` / `1.1.1.1,8.8.8.8` / `data/builds` | the BuildKit image, the Docker network builders use, their (public) resolvers, checkouts |
| `CP_SECRETS_KEYS` | unset | `id:base64key,...` (32-byte keys, first one wraps); turns on environment variables |
| `CP_DEPLOY_QUEUE_TIMEOUT` / `_TIMEOUT` | `5m` / `10m` | how long a deployment may wait for a host or for the agent to take it / for the agent to finish it |
| `CP_DEPLOY_CONCURRENCY` / `_POLL` | `20` / `1s` | deployments carried out at once per api replica / how often a running one checks its command |
| `CP_AUDIT_RETENTION` / `CP_HOST_EVENT_RETENTION` | `9600h` / `2160h` | how long the audit log and hosts' own events are kept before they are archived and deleted (`0` keeps them) |
| `CP_RETENTION_INTERVAL` / `CP_RETENTION_WITHOUT_ARCHIVE` | `1h` / `false` | how often expired rows are looked for; whether to delete them when there is no object storage to keep a copy in |
| `CP_DISK_RETENTION` | `168h` | how long the data of a detached disk, or of a deleted service's disk, is kept before the host is told to delete it |
| `CP_DEPLOY_DRAIN_DELAY` | `2s` | how long an instance that is being replaced or removed stays up after the router was told to stop sending it requests |
| `CP_CONTAINER_PIDS` | `1024` | process limit per container |
| `CP_PORT_MIN` / `_MAX` | `20000` / `29999` | host ports handed to services and sandboxes (per host) |
| `CP_SANDBOX_RUNTIMES` | `node22=node:22-bookworm,python312=python:3.12-bookworm,ubuntu=buildpack-deps:noble` | the images behind a sandbox's runtimes (`id=image,…`) |
| `CP_SANDBOX_DOMAIN` | `sandbox.<CP_EDGE_DOMAIN>` | api and edge: where a sandbox's ports are served, `<id>-<port>.<domain>`; unset with no edge domain: not served |
| `CP_SANDBOX_START_TIMEOUT` | `10m` | how long a host may take to start a sandbox (the first pull of its image included) |
| `CP_SITES_BUCKET` / `_REGION` / `_ENDPOINT` / `_PREFIX` | the S3 settings above / `sites` | where agents publish static sites |
| `CP_EDGE_DOMAIN` / `_CNAME_TARGET` | unset / `edge.<domain>` | platform domain (api: names services, edge: required) / where users point their own domains |
| `CP_EDGE_HTTP_ADDR` / `_HTTPS_ADDR` | `127.0.0.1:8080` / unset | listeners of the edge role; https is required unless TLS is off |
| `CP_EDGE_TLS` | `off` | `off`, `files` or `acme` |
| `CP_EDGE_TLS_CERT_FILE` / `_KEY_FILE` | unset | `files` mode |
| `CP_EDGE_ACME_EMAIL` / `_AGREE` / `_CA` / `_DIR` | unset / `false` / Let's Encrypt / `data/acme` | `acme` mode; `_AGREE=true` accepts the CA's terms |
| `CP_EDGE_DNS_PROVIDER` / `_TOKEN` | unset | `cloudflare`: issues the platform wildcard certificate with DNS-01 |
| `CP_EDGE_TRUST_FORWARDED` | `false` | keep a client's `X-Forwarded-For` / `-Proto` (only behind a load balancer you trust) |
| `CP_EDGE_INGEST_TOKEN` | – | router: that router's own token (`transform-cp edges add NAME` prints it once), with which it reports request counts and learns how many routers are alive. Api: the old shared secret (16+ characters), still accepted unless `CP_EDGE_INGEST_LEGACY=false` |
| `CP_EDGE_INGEST_LEGACY` | true | api only: accept the old shared `CP_EDGE_INGEST_TOKEN` next to per-router tokens |
| `CP_EDGE_CLIENT_PER_SEC` | 100 | router only: most requests a second one client address may send to one hostname (burst twice that, 429 beyond); `0` turns it off |
| `CP_EDGE_INGEST_URL` | – | router only: the api role's address, where request counts are reported |
| `CP_EDGE_METRICS_FLUSH` | `10s` | router only: how often request counts are reported |
| `CP_EDGE_METRICS_ADDR` | `127.0.0.1:9466` | `/healthz`, `/readyz`, `/metrics` |
| `CP_EDGE_RESPONSE_TIMEOUT` / `_RELOAD_INTERVAL` / `_MAX_HEADER_BYTES` | `60s` / `1m` / `65536` | upstream response wait / full route resync / request header cap |
| `CP_RATE_ANON_PER_MIN` / `_BURST` | `120` / `30` | requests a client address may make to the unauthenticated endpoints (sign-in, registry token, deploy hooks, CLI config); `0` turns the class off |
| `CP_RATE_API_PER_MIN` / `_BURST` | `1200` / `200` | authenticated requests per user |
| `CP_RATE_HEAVY_PER_MIN` / `_BURST` | `60` / `20` | costly operations (deploys, imports, shell tickets, settings, domains) per user |
| `CP_RATE_LOGIN_PER_MIN` / `_BURST` | `10` / `10` | sign-in, sign-up and password requests, per client address and per account |
| `CP_RATE_AUTH_FAIL_PER_MIN` / `_BURST` | `30` / `10` | requests with bad credentials per client address; past it the address is refused before its credentials are checked |
| `CP_REDIS_URL` / `CP_RATE_REDIS_TIMEOUT` | unset / `50ms` | share the rate limits between api replicas through Redis (`redis://`, a secret); the longest one call may take before the request is allowed under the local limit |
| `CP_TRUSTED_PROXIES` | unset | CIDRs of the load balancers whose `X-Forwarded-For` is believed (the rightmost address that is not one of them is the client); **set it behind a balancer** |
| `CP_MAX_OWNED_ORGS` / `CP_MAX_DEPLOY_HOOKS` | `10` / `20` | organizations one user may own / deploy hooks one project may have |
| `CP_LOG_LEVEL` | `info` | |

## Rules

- **All tests live in `tests/`.** No `_test.go` under `internal/`, `cmd/` or `gen/`;
  `make lint` fails if one appears. Items a test needs are exported. Shared helpers
  are in `tests/support/`.
- Docker-backed tests skip unless `DOCKER_TESTS=1`, and only create containers named
  `cp-it-*` labeled `cp-it=true`. The machine also runs unrelated `transform-*`
  containers; never touch them.
- `make lint` also fails on a tracked file whose name starts with `-` or contains a newline, which is what
  a command writing its output as a path leaves behind.
- The shared proto is not edited from here. `buf.gen.yaml` supplies `go_package`.

## Dev stack ports (all on 127.0.0.1)

| Service | Port |
|---|---|
| Postgres (`cp`/`cp`/`cp`) | 15432 |
| Registry | 15000 |
| S3 mock (bucket `cp-dev`) | 19090 |
| Redis (optional, shared rate limits) | 16379 |

These avoid 5432 and 8080, which other stacks on this machine already use.
