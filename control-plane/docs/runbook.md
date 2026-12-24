# Runbook

How to run Transform's control plane, and what to do when an alert fires. The alerts are in
`deploy/observability/alerts.yml`; each one links to the section of this file that carries its
name. Commands that start with `transform-cp` run on a machine that has the role's environment
(`CP_DATABASE_URL` and the rest); `transform` is the CLI, signed in as a platform administrator
where it says so. The threat model is `docs/threat-model.md`.

## The parts

| Role | Command | Needs | Scale |
|---|---|---|---|
| **api** | `transform-cp api` | PostgreSQL, object storage, the identity provider; the agent gateway (`CP_AGENT_ADDR`) and the peer address (`CP_PEER_ADDR`) when it serves hosts | several replicas; give them the same `CP_SESSION_SECRET` and `CP_SECRETS_KEYS` |
| **worker** | `transform-cp worker` | PostgreSQL, object storage, the registry, **the Docker socket (root on its machine)**, and `/dev/kvm` with the runner image for `CP_BUILD_SANDBOX=firecracker` | several; each runs `CP_BUILD_CONCURRENCY` builds. Use dedicated machines. |
| **edge** | `transform-cp edge` | PostgreSQL, the agents' private addresses, ports 80 and 443 | several behind a balancer |
| **agent** | `transform-agent` (see `host-agent/README.md`) | Docker, a certificate from `hosts enroll` | one per machine that runs customer containers |
| **migrate** | `transform-cp migrate` | PostgreSQL | run once per release, before the new roles start |

`GET /healthz` says a role is alive and needs nothing (the api and edge serve it on their listeners, the worker on its
metrics address); the api's `GET /readyz` also checks that PostgreSQL answers. Metrics are on a private address per role: `CP_METRICS_ADDR` (api, default
`127.0.0.1:9464`), `CP_WORKER_METRICS_ADDR` (`:9465`) and `CP_EDGE_METRICS_ADDR` (`:9466`). Do not expose them.

State lives in **PostgreSQL** (everything), **object storage** (build logs, archived runtime logs,
static sites, blobs) and the **hosts' Docker volumes** (customer disks). Everything else can be
rebuilt.

## First install, in order
1. PostgreSQL 16 and an S3-compatible bucket; the registry; the identity provider.
2. `transform-cp ca init --dir /etc/transform/ca --server-name gateway.example.com` (the agent CA).
3. `transform-cp registry init --dir /etc/transform/registry` (the registry token key).
4. `transform-cp secrets keygen` and put the result in `CP_SECRETS_KEYS`.
5. `transform-cp migrate`, then start the api, then the worker and edge.
6. `transform-cp hosts enroll host-1 --out ./host-1` and install `agent.pem`, `agent.key`, `ca.pem` on the host.

Configuration is `CP_*` environment variables, documented in `README.md` and read in `internal/config`. A secret can come from a file
instead: set `NAME_FILE` to its path.

## What a backup must also contain
The database is not enough. Without the keys below, a restored database is unreadable or its hosts cannot connect.

| What | Where it is | If it is lost |
|---|---|---|
| PostgreSQL | `deploy/backup/backup.sh` | everything |
| **`CP_SECRETS_KEYS`** | your secret manager | **every environment variable is unrecoverable**; customers must set them again |
| The agent CA directory (`CP_AGENT_CA_DIR`: `ca.key`, `ca.pem`, the gateway certificate) | a secret manager or an encrypted volume | hosts cannot connect until you create a new CA and re-enroll **every** host |
| The registry key directory (`CP_REGISTRY_KEY_DIR`) | the same | new keys can be made, but the registry must accept them; running services are unaffected |
| `CP_SESSION_SECRET`, `CP_PEER_TOKEN`, `CP_EDGE_INGEST_TOKEN`, the GitHub App private key and webhook secret, OIDC client secrets | the same | everyone is signed out; replace the rest from their providers |
| Object storage | the provider's versioning or replication | build logs, archived logs and sites |
| **Customer disks** (Docker volumes on hosts) | not covered by anything here | **the data**: back up the volume directory on hosts that carry disks, or have customers keep their own copy. A disk lives on exactly one host. |

**Keep the keys and the database dump in different places with different access.** A dump with the
`CP_SECRETS_KEYS` next to it gives up every customer secret.

## Backups and restores
`deploy/backup/` has three scripts (POSIX `sh`; they need `pg_dump`, `pg_restore` and `psql`, which
the `postgres:16` image has).

```sh
# Hourly: dump, check the dump can be read, write its checksum, delete dumps older than KEEP_DAYS.
DATABASE_URL=postgres://backup@db/cp BACKUP_DIR=/var/backups/transform KEEP_DAYS=14 \
  BACKUP_UPLOAD_CMD=/usr/local/bin/copy-offsite  deploy/backup/backup.sh

# Daily: restore the newest dump into a scratch database, read it back, drop the scratch database.
ADMIN_DATABASE_URL=postgres://admin@db/postgres BACKUP_DIR=/var/backups/transform \
  EXPECTED_SCHEMA_VERSION=22  deploy/backup/restore-check.sh
```

- `copy-offsite` is any program that takes the dump's path (`aws s3 cp`, `rclone`, `restic`). Without one,
  the dump sits on the machine that may fail with the database.
- Set `EXPECTED_SCHEMA_VERSION` to the newest migration number of the version you run; a dump older than
  that fails the check.
- **Alert on the exit status of both**, and on `backup.sh` not having run for two intervals. A backup
  that fails quietly is the usual way to lose data.
- Put the password in `~/.pgpass` (or `PGPASSFILE`), not in the URL: a command line is visible to every user on the machine.
- Point-in-time recovery (WAL archiving) is the next step up if an hour of loss is too much; use your
  PostgreSQL provider's feature or `pgBackRest`. These scripts are the minimum.

### Restoring after a disaster
1. Stop every api, worker and edge. Agents keep running their containers; they reconnect later.
2. Create an empty database and a role for it, on a new server if the old one is gone.
3. `TARGET_DATABASE_URL=postgres://.../cp deploy/backup/restore.sh /var/backups/transform/transform-cp-<time>.dump`.
   It refuses a database that already has tables.
4. Put the saved keys back (`CP_SECRETS_KEYS`, the CA and registry directories) and point `CP_DATABASE_URL` at the new database.
5. `transform-cp migrate` if the release you run is newer than the dump, then start the api, worker and edge.
6. `transform hosts` (as a platform administrator): hosts show `online` as agents reconnect. Containers kept running
   throughout. Check each service with `transform status`; a deployment that was in flight when the database was lost
   may have to be run again.
7. Anything written after the dump is lost: pushes since then are not in the database. Push again or press
   deploy; GitHub still has the code.

## Releasing a new version
1. Read the new migrations. They are applied once and in order; the `Down` sections in the files are for development, do not run them in production.
2. `transform-cp migrate` against the production database (a backup first).
3. Roll the roles one at a time, api first. Migrations are written to be applied before the new code starts, so run `migrate` first, and do not skip releases.
4. Agents are upgraded separately and the control plane never sends a command an old agent did not advertise, so
   a mixed fleet works; features that need a capability wait for hosts that have it.
5. After: watch `ApiErrorRateHigh`, `BuildQueueStuck` and `HostOffline` for ten minutes.

## Choosing the build sandbox
`CP_BUILD_SANDBOX` is `docker` (the default: a rootless BuildKit container per build) or `firecracker` (a microVM per build; the threat model's section 5.4 says what each leaves open). A worker runs one of them; workers on different sandboxes can serve the same installation.

For `firecracker`, on every worker machine:
1. The machine must have `/dev/kvm` (bare metal, or a cloud VM with nested virtualization). The worker passes it to each runner container, so the worker's user needs only Docker access, not the `kvm` group.
2. Put the runner image on the machine: `make microvm-image` in `control-plane` builds `transform-vmrunner:dev` from the pinned Firecracker release and guest kernel in `deploy/microvm/` (it needs network access to fetch them; the downloads are checked against checksums), or `docker pull` a copy you built and pushed. `CP_BUILD_VM_IMAGE` names it.
3. Set `CP_BUILD_MEMORY_MB` at least 512 above `CP_BUILD_DISK_MB`: the VM's memory is what is left after the scratch disk. `CP_BUILD_CPUS` is the vCPU count (rounded up); `CP_BUILD_VM_BOOT_TIMEOUT` (90 s) is how long a VM may take to answer.
4. Start the worker. It boots one VM as its start-up check and refuses to start if that fails, saying which part is missing. The log line `build sandbox` says which sandbox it runs.

To go back, set `CP_BUILD_SANDBOX=docker`; nothing else changes. Updating the guest kernel or Firecracker means editing the pinned URLs and checksums in `deploy/microvm/Dockerfile`, rebuilding the image and restarting workers.

## Sandboxes on the hosts
A host runs sandboxes unless its agent says `AGENT_SANDBOXES=false` (placement then avoids it). They are containers with
the sandbox profile (eight capabilities, an init, the organization's own sandbox network); for a stronger boundary install
gVisor, register `runsc` with Docker and set `AGENT_SANDBOX_RUNTIME=runsc` on those hosts. Their ports are served by the
routers at `<id>-<port>.<CP_SANDBOX_DOMAIN>`: point a wildcard DNS record for that domain at the routers (with DNS-01, the
routers get its wildcard certificate themselves). `CP_SANDBOX_RUNTIMES` chooses the images; the first start of each on a
host pulls it, which is the slow part (`CP_SANDBOX_START_TIMEOUT`). The `sandboxes` task stops those whose time is up;
`select id, org_id, expires_at from sandboxes where status = 'running' and expires_at < now() - interval '5 minutes'`
should return nothing.

## Deleting a team or a project
`deleteOrg` and `deleteProject` hide it at once; the `deletions` task removes the rest (containers, disks, files, rows),
usually within a minute. It waits for the hosts to delete the disks, up to a day for a host that is away; a deletion
that waits is visible as `select id, deleting_at from projects where deleting_at is not null` (and `orgs`). Images in the
registry (old builds, deleted snapshots, deleted projects') are freed by the registry's garbage collection: run
`registry garbage-collect /etc/docker/registry/config.yml` in the registry's container during a quiet hour (it must not
accept pushes meanwhile).

## Moving routers to their own tokens
Every router proves itself to the api with a token of its own, so that one that is stolen or retired is revoked alone and the api knows how many routers are alive (each divides an organization's request limit by that count).
1. On a machine with `CP_DATABASE_URL`: `transform-cp edges add edge-1`. It prints `CP_EDGE_INGEST_TOKEN=edg_...` once; only a hash is stored. Repeat for each router (`transform-cp edges list` shows them and when each last reported).
2. Put each token in that router's environment (the variable has the same name as before, but now means *that router's own* token), and restart the router. The api needs no restart.
3. Watch `cp_edge_ingest_legacy_total` stop growing, then set `CP_EDGE_INGEST_LEGACY=false` on the api (and unset its `CP_EDGE_INGEST_TOKEN`). From then on the shared token is refused.
4. A router that is lost or stolen: `transform-cp edges revoke edge-1`. Its token answers 401 at once, and the router stops counting as alive 90 seconds after its last report.
Keep the ingest path (`/internal/edge/metrics`) off the internet: route it on the internal network only. A router reports every `CP_EDGE_METRICS_FLUSH` (default 10s, at most 1m) even when idle.

## Rotating keys
| Key | How | Effect |
|---|---|---|
| **Secrets key** | `transform-cp secrets keygen`; put the new key *first* in `CP_SECRETS_KEYS` beside the old ones; roll the roles; run `transform-cp secrets rewrap`; remove the old key | none visible; do it yearly and after any suspected leak |
| **A host's certificate** | `transform-cp hosts enroll NAME --rotate --out DIR`, install the files, restart the agent | the old certificate stops working at once |
| **A lost or stolen host** | `transform-cp hosts disable NAME` | it is refused at its next message; services on it need another host |
| **Registry key** | `transform-cp registry init --dir NEWDIR`, point `CP_REGISTRY_KEY_DIR` at it, give the registry the trusted-key file that command writes, roll | in-flight builds fail once; retry them |
| **`CP_SESSION_SECRET`** | change it on **all** replicas at once | everyone is signed out; sign-in state, registry tickets and commands waiting in the agent outbox sealed with the old value are no longer readable, so do it when no deployment is running |
| **Deploy hook** | create a new hook, change the caller, revoke the old one (`transform deploy-hooks revoke`) | the old URL answers 404 immediately |
| **A router's ingest token** | `transform-cp edges add NEWNAME`, set the printed token as `CP_EDGE_INGEST_TOKEN` on that router and restart it, then `transform-cp edges revoke OLDNAME` | none: the old token is refused at once, the new one works at once |
| **The old shared ingest token** | see "Moving routers to their own tokens" below, then unset `CP_EDGE_INGEST_TOKEN` on the api | none once every router has its own |
| **The edge key** (deployment protection) | `delete from platform_keys where name = 'edge'`, then restart the api replicas and the routers (the next to start makes a new one) | every protection cookie and shareable link stops working; visitors sign in or type the password again |
| **A webhook's signing secret** | create a new webhook for the same address, change the receiver to accept it, delete the old one | the old secret signs nothing more |

## Setting up metrics and alerts
Everything is in `deploy/observability/`: `prometheus.yml` (scrape jobs), `alerts.yml` (21 rules), and a
Grafana dashboard with its provisioning. Locally, `docker compose -f deploy/compose.dev.yaml --profile observability up`
starts Prometheus on `127.0.0.1:19091` and Grafana on `127.0.0.1:13000`. In production, add the three jobs to
your Prometheus (edit the targets), load `alerts.yml`, route `severity: critical` to a pager and `warning` to a chat
channel through Alertmanager, and import `grafana/dashboards/transform-overview.json`.

The queue gauges (`cp_builds`, `cp_deployments`, `cp_hosts`, `cp_jobs`, ...) are read from the database and are the same on
every api replica: use `max()`, never `sum()`. If `cp_ops_metrics_up` is 0, the api cannot reach its database (see `DatabaseUnreachable`).

Test the rules after editing them: `promtool test rules deploy/observability/alerts_test.yml` (the
integration test `tests/integration/observability` does it).

## Limits and quotas
Set per process in the environment; `0` turns a rate class off.

| Variable | Default | What |
|---|---|---|
| `CP_RATE_ANON_PER_MIN`, `_BURST` | 120, 30 | sign-in, token endpoint, deploy hooks, CLI config: per client address |
| `CP_RATE_API_PER_MIN`, `_BURST` | 1200, 200 | every authenticated request, per user |
| `CP_RATE_HEAVY_PER_MIN`, `_BURST` | 60, 20 | deploys, imports, shell tickets, settings, domains, per user |
| `CP_RATE_LOGIN_PER_MIN`, `_BURST` | 10, 10 | sign-in, sign-up and password requests, per client address and per account |
| `CP_RATE_AUTH_FAIL_PER_MIN`, `_BURST` | 30, 10 | requests with bad credentials, per client address |
| `CP_REDIS_URL` | unset | share the four classes between api replicas through Redis (`redis://` or `rediss://`; a secret, `_FILE` works). Unset: each process limits on its own. |
| `CP_RATE_REDIS_TIMEOUT` | 50ms | longest one call to Redis may take; past it the request is allowed under the process's own limit |
| `CP_EDGE_CLIENT_PER_SEC` | 100 | router: most requests a second one client address may send to one hostname (burst twice that); `0` turns it off |
| `CP_EDGE_INGEST_LEGACY` | true | api: keep accepting the shared `CP_EDGE_INGEST_TOKEN`; set `false` once every router has its own token |
| `CP_AUDIT_RETENTION` | 9600h (400 days) | how long the audit log is kept before it is archived and deleted; `0` keeps it for ever |
| `CP_HOST_EVENT_RETENTION` | 2160h (90 days) | the same for hosts' own events (connections, enrollments); `0` keeps them |
| `CP_RETENTION_INTERVAL` | 1h | how often expired rows are looked for (at least 1m; `0` turns retention off) |
| `CP_RETENTION_WITHOUT_ARCHIVE` | false | delete expired rows even when there is no object storage to keep a copy in (otherwise nothing is deleted without one) |
| `CP_TRUSTED_PROXIES` | none | addresses (CIDR) whose `X-Forwarded-For` is believed. **Set this behind a load balancer**, or all clients share the balancer's bucket. |
| `CP_MAX_OWNED_ORGS` | 10 | organizations one user may own |
| `CP_MAX_DEPLOY_HOOKS` | 20 | hooks per project |
| `CP_AGENT_LOG_LINES_PER_SEC` | 3000 | log lines per host per second |
| `CP_BUILD_CONCURRENCY`, `CP_BUILD_ORG_CONCURRENCY` | see README | builds at once per worker, and per organization |
| `CP_DISK_RETENTION` | 168h | how long a detached or deleted disk's data is kept |

Plan limits (services, instances, instance types, disk, concurrent builds, **builds per day**, **custom domains**, **requests per second at the edge**, **how long the timeline and deployment history are kept** (`event_retention_days`: older rows are archived to object storage, then deleted),
shell, log and metrics retention) are rows of the `plans` table: `transform plan` shows an organization's, and
`transform plan set <plan> --org <slug>` (platform administrators) moves it. A refused request is 429 `rate_limited`
with `Retry-After`; a plan refusal is 402 `plan_required` and names the plan that allows it.

## Alerts
Each section: what it means, what to look at first, what usually causes it, what to do.

### ControlPlaneDown
A role stopped answering its metrics port for two minutes. *Look:* `up{job=~"transform-cp-.*"}` to see which role and
instance; `systemctl status` or the container's log on that machine. *Causes:* the process crashed (look for a `panic` line),
the machine is gone, the metrics address changed. *Do:* restart it; if it crashes at start, read the first error: it is
almost always configuration (`invalid configuration:` lists every problem at once) or the database. One replica down of
several is not an outage; the only role with no spare is a single worker (builds stop) or a single edge (sites stop).

### ApiErrorRateHigh
More than 2% of API requests ended in a 5xx for ten minutes. *Look:* the dashboard's "Server errors" and "Latency by route"
panels to see whether one route or all; `cp_http_requests_total{status=~"5.."}` by `route`; the api log lines with
`level=ERROR` and the request id (the `X-Request-Id` of a failing response finds its log line). *Causes:* the database
(see `DatabaseUnreachable`, `DatabasePoolExhausted`), the identity provider being down (that is 503, not 401), object
storage, a bad release. *Do:* fix the dependency; if it began with a release, roll back the api.

### ApiLatencyHigh
The 95th percentile is above two seconds, streams excluded. *Look:* which route; the database pool panel; the machine's CPU.
*Causes:* a slow query after a growth in one table (runtime logs, events), a saturated pool, a noisy neighbour on the machine.
*Do:* if the pool is saturated, find long queries (`select pid, now() - query_start, query from pg_stat_activity where state <> 'idle' order by 2 desc`)
and add replicas or connections; otherwise investigate the route.

### DatabaseUnreachable
The api could not read its own database for three minutes (`cp_ops_metrics_up == 0`). The api cannot serve most requests.
*Look:* `readyz`; the database host; connection limits (`max_connections`); disk full on the database server. *Do:* restore
the database. If it is gone, follow "Restoring after a disaster". Agents keep customer containers running meanwhile; the
edge keeps routing from its last route table.

### DatabasePoolExhausted
Queries keep waiting for a connection on one instance. *Look:* "Database connections" panel (acquired against max).
*Causes:* slow queries holding connections, a long-held transaction, too small a pool for the traffic. *Do:* find and fix the
slow query; add api replicas; raise the pool if the database has headroom.

### NoAgentsConnected
The database says hosts are online but no gateway holds a session. Deploys and shells cannot work. *Look:* `cp_agents_connected` per
replica; the gateway's address and certificate (`CP_AGENT_ADDR`, the gateway certificate's expiry and names); the agents' log
(`journalctl -u transform-agent`). *Causes:* the gateway certificate expired or its name does not match what agents dial; a
firewall or load balancer change; the CA directory changed. *Do:* fix the connection; `transform-cp hosts list` shows when each host was last seen.

### HostOffline
A host has not reported for ten minutes. Its services are down unless they run elsewhere; **a service with a disk cannot move** and
waits for that host (its events say `disk.host_unavailable`). *Look:* the host (power, network, disk full, Docker); the agent's log.
*Do:* restore the host; if it is gone for good, disk services lose their data unless the volume directory can be recovered;
move other services by redeploying (they place on another host). `transform-cp hosts disable NAME` stops sending it work.

### AgentCommandsStuck
A command to an agent has been open for over ten minutes. *Look:* `select request_id, host_id, status, created_at from agent_commands where status in ('pending','sent','accepted') order by created_at limit 20`.
*Causes:* the host is offline (commands wait for it by design), or the agent accepted and never finished (a stuck pull or a hung Docker).
*Do:* if offline, see `HostOffline`. If the host is up, look at the agent's log and `docker ps` for a stuck operation; restart the agent
(it picks up where it left off).

### ContainerCrashLoop
More than twenty crashes or out-of-memory kills in ten minutes across the platform. *Look:* the "Container events" panel; `transform events`
for the service (as its owner) or the `events` API for a service environment; `result` labels on `cp_container_events_total`.
*Causes:* a customer's service crashing on start (their bug), a limit set too low (`oom`), a host under memory pressure killing neighbours.
*Do:* if it is one service, tell the owner (its events and logs show the cause). If many services on one host, treat the host as overloaded (`HostOffline`
steps, then move work).

### BuildQueueStuck
A build has been queued for over ten minutes. *Look:* `up{job="transform-cp-worker"}`; `select id, status, created_at from builds where status = 'queued' order by created_at`;
the worker's log. *Causes:* no worker is running; workers cannot reach Docker or pull the BuildKit image (`CP_BUILD_IMAGE`); with `CP_BUILD_SANDBOX=firecracker`, a worker whose start-up check failed
(the log says `a test VM could not be started` or `did not come up`: no `/dev/kvm`, the runner image missing, or a host without nested virtualization), or VMs that fail to boot (builds then end `internal` with "the builder exited before it was ready" and the VM's console);
all slots are taken by long builds (`CP_BUILD_CONCURRENCY`); a worker crashed with builds claimed (they are taken over after the lease expires). *Do:* start or fix workers;
raise concurrency if the machines have room.

### BuildsFailing
More than half of recent builds fail for reasons on our side (`internal`, or `source` when the commit cannot be fetched). *Look:* `cp_builds_finished_total` by `failure`; the worker's log;
GitHub's status; the registry; object storage; disk space on the worker (`failure=disk`). *Do:* fix the dependency. Users' own failures (`build`, `timeout`, `oom`, `limit`, `config`) do not count here.

### DeploymentsStuck
A deployment has waited over fifteen minutes to start. *Look:* `select id, service_env_id, status, error, created_at from deployments where status = 'pending' order by created_at limit 20`;
the service's events. *Causes:* no host has room or the capability the service needs (placement says why in the deployment's events: `no host ...`);
a disk service waiting for its host; the queue timeout (`CP_DEPLOY_QUEUE_TIMEOUT`) has not elapsed yet. *Do:* add capacity or fix the host; the deployment fails with the reason when its queue time ends.

### JobsRetrying
Background jobs in a queue keep failing and retrying. *Look:* `select queue, kind, attempt, errors[array_length(errors,1)] from river_job where state = 'retryable' order by scheduled_at limit 20`.
*Causes:* GitHub rate limits or outage (pipeline jobs snooze, they do not burn attempts), object storage errors (log archiving), a bug in a job.
*Do:* fix the dependency; retryable jobs recover on their own.

### JobsDiscarded
A job gave up for good in the last hour. *Look:* `select id, queue, kind, finalized_at, errors[array_length(errors,1)] from river_job where state = 'discarded' order by finalized_at desc limit 20`.
*Causes:* a push could not be resolved (a deleted commit, an unreadable `transform.yaml`: the push's check run says why), or a defect. *Do:* decide per job: most are a single
customer's push that will not resolve and need nothing; a pattern across customers is a bug.

### RetentionFailing
Expired rows are not being archived and deleted: no run has finished cleanly for six hours. The timeline, deployment history, audit log and host events then keep growing. *Look:* the api log line `retention` (the error) or
`retention: nothing is deleted because there is no object storage...`; `cp_retention_runs_total{result}` (`error`, or `skipped` when there is nowhere to keep a copy) and `cp_retention_rows_total{table,result}`.
*Causes:* object storage down or its credentials changed (the copy fails, so nothing is deleted: that is the design); **no object storage configured** (`CP_BLOB_DIR` or `CP_S3_*`) while `CP_RETENTION_WITHOUT_ARCHIVE` is not `true`;
the database refusing the deletes (locks, disk full); every api replica restarting before its first run (the first run is a minute after start). *Do:* fix the cause; the next run (hourly, `CP_RETENTION_INTERVAL`) continues where the last
stopped and nothing is lost: a batch is copied, then deleted by the ids that were copied. A row copied twice by an interrupted run is read back once. To delete without keeping copies, set `CP_RETENTION_WITHOUT_ARCHIVE=true`; to look at what was removed, `transform-cp archive get --table T [--org SLUG] --from DATE --to DATE`.

### EdgeErrorRateHigh
More than 5% of edge responses are 5xx. *Look:* `edge_requests_total` by `kind` and `class`; "Edge" panels; the edge's log. *Causes:* upstream services failing (customers'), a host down (see `HostOffline`), the route table empty
(the edge could not read the database). *Do:* if it is one service, it is the customer's; if broad, check hosts and the database.

### EdgeBreakersOpen
The router stopped sending traffic to some upstreams after repeated failures. *Look:* which services are failing (the 5xx panel by route kind) and their hosts. *Causes:* a crashed or overloaded container, a host down.
*Do:* usually self-heals when the upstream answers again. A breaker that stays open for a healthy service means the route points at a port nothing listens on: redeploy it.

### EdgeRateLimiting
A router has refused requests with 429 for a quarter of an hour. Two limits do it: an organization over its plan's `edge_requests_per_sec` (the message says "more requests than its plan allows"), and one client
address over `CP_EDGE_CLIENT_PER_SEC` to one hostname. *Look:* the router's access log lines with `kind=limited` (host, client address); `edge_requests_total{kind="limited"}`; `transform plan` for the organization
(`requests per second`). A tenant sees the refusals as 4xx in `transform metrics`. *Causes:* a real traffic peak, a crawler or a script, an attack on one site, or a router that carries more than its share (the plan's rate
is divided by the routers alive, which is exact only when the load balancer spreads requests evenly: use round-robin or least-connections, not sticky sessions). *Do:* a legitimate tenant: move it up a plan
(`transform plan set <plan> --org <slug>`, effective within a minute when the routers reload routes). A client address: block it at the load balancer; to stop limiting clients, set `CP_EDGE_CLIENT_PER_SEC=0`.
Behind a load balancer set `CP_EDGE_TRUST_FORWARDED=true`, or every client looks like the balancer and shares one bucket.

### EdgeLegacyToken
A router is reporting request counts with the old shared token (`CP_EDGE_INGEST_TOKEN` on the api), which cannot be revoked per router. *Do:* follow "Moving routers to their own tokens".

### CredentialGuessing
Clients keep failing authentication past the limit, which is what guessing tokens or API keys looks like (or a script with a revoked key in a retry loop).
*Look:* api log lines `authentication failed` with their request ids and client addresses (the reason stays in the log, never in the response); `cp_rate_limited_total{class="auth_fail"}`.
*Do:* a broken integration: tell its owner. A real attack: the limit already refuses those addresses before checking credentials; block them at the load balancer. If a real key may have leaked, revoke it at the identity provider (it stops working within 60 seconds).

### RateLimitStoreDown
The api cannot reach the Redis that holds the shared rate limits (`CP_REDIS_URL`). Requests are not refused: each replica falls back to limiting on its own, so the platform is only a little
more permissive (N replicas allow N times the rate) until Redis is back. *Look:* `cp_rate_limit_store_errors_total` per instance; the api log line `rate limiter: the shared store failed` (at most one every 30 seconds, with the error);
Redis itself (`redis-cli -u "$CP_REDIS_URL" ping`), its memory and `maxmemory-policy`. *Causes:* Redis down or restarting, a network change, a timeout set too low for the network (`CP_RATE_REDIS_TIMEOUT`, default 50 ms),
a wrong password after a rotation. *Do:* restore Redis; nothing needs restarting, the next request uses it again. Losing Redis's data only resets everyone's buckets to full. To run without it, unset `CP_REDIS_URL`.

### LogIngestDropping
Runtime log lines are being dropped for fifteen minutes. *Look:* `cp_runtime_log_lines_total` by `result` (`rate_limited` is a host over its line rate, `dropped` is a service over its own cap);
the services' logs show a `[transform] N log lines were dropped` line. *Do:* nothing urgent: the platform is protecting itself. A noisy service should log less; raise `CP_AGENT_LOG_LINES_PER_SEC` only if the database has room.

## Incidents

### A deploy hook URL leaked
`transform deploy-hooks` lists hooks (name, environment, the last four characters). Create the replacement first, update the caller, then `transform deploy-hooks revoke <name> --yes`.
The old URL answers 404 at once. A hook only deploys its own branch, so the damage is unplanned deploys of code already in the repository.

### An API key or sign-in leaked
Revoke the key or the user's sessions at the identity provider. Keys stop working within `CP_API_KEY_CACHE_TTL` (60 seconds by default). The audit log (`GET /api/v1/orgs/{org}/audit`) shows what the credential did.
Shell tickets are bound to the credential that asked for them and live 30 seconds, so a leaked ticket alone is useless.

### A tenant is abusing the platform
Suspend the organization: `transform org suspend <slug> --reason "terms of service, report 42" --yes` (a platform administrator; the reason is shown to its members, so write nothing private in it). Within seconds: the routers answer 503 "this site is
unavailable" for every name it owns; nothing in it can be changed or started through the API, deploy hooks or pushes (`org_suspended`, with the reason); queued builds end and running ones are told to stop; open shells are closed and new ones refused.
**Its containers keep running**, so nothing is lost and `transform org resume <slug>` brings it back at once. If the abuse is the running workload itself (mining, an attack from the container), also stop it: as a platform administrator,
`transform suspend <service> --org <slug>` per service (a platform administrator who is a member of the organization may still act in it while it is suspended; platform administrators are not members by default, and nothing here adds them), or take the host out of service (`transform-cp hosts disable NAME`, which affects every tenant on it). To lower what they can start meanwhile,
`transform plan set hobby --org <slug>`. Its sandboxes stop when their time is up, at most the plan's longest; to stop them now,
`update sandboxes set expires_at = now() where org_id = (select id from orgs where slug = '<slug>') and status = 'running'` and
the `sandboxes` task removes them within 15 seconds. Keep the audit entries: `org.suspended` and `org.resumed` record who and why.

### A host may be compromised
`transform-cp hosts disable NAME` immediately: it is refused at its next message. Treat everything on it as exposed: customer secrets set on its services (rotate with the owners), its disks' data. Rebuild the host from scratch and enroll it as a new host
with `hosts enroll`. Review the audit log and the events of the services that ran on it.

### The secrets key is lost
Restore it from your secret manager. If it is truly gone, the sealed variables are unrecoverable by design: customers set their variables again (`transform env import`). Create a new key (`secrets keygen`), start with it, and tell them.

### The database is full or slow because of runtime logs
Logs are partitioned by day and expire by plan retention. If the janitor failed (check `JobsDiscarded` and the api log for `logstore`), partitions are not dropped: archive and drop old ones by hand, oldest first, after confirming the object-storage archive exists.

## Capacity notes
- **Ports:** services get host ports from `CP_PORT_MIN` to `CP_PORT_MAX` (per host). A host runs out of ports before memory if there are many tiny services.
- **Hosts with disks** cannot be drained: their services are pinned. Plan maintenance windows for them.
- **Database size:** runtime logs and metrics dominate. Watch the size of `runtime_logs_*` partitions; plan retention sets the ceiling.
- **Workers:** each build uses up to `CP_BUILD_CPUS`, `CP_BUILD_MEMORY_MB` and `CP_BUILD_DISK_MB`; size machines for `CP_BUILD_CONCURRENCY` times that.
