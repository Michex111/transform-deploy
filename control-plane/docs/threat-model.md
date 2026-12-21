# Threat model

What the platform defends, against whom, where the trust boundaries are, and what it does not
defend. It is written for the person deciding whether to run this with other people's code, and
for the person changing a feature that crosses a boundary. Each rule below names the code or the
test that holds it, so a change that breaks a rule is a change someone has to argue for.

If you add a feature that takes input from outside a boundary, add a section here in the same
change. The sections for the shell, deploy hooks, log ingestion and the edge metrics path were
added with Phase 19 and are the model for that.

## 1. What is being protected

| Asset | Why it matters |
|---|---|
| **Customer source and build outputs** (mirrors, images, static sites) | one organization's code must never reach another's builds, containers or logs |
| **Environment variables and secrets** | API keys and database passwords of customers |
| **Customer data on disks** (persistent volumes) | the only copy of it may be on one host |
| **The control plane's own keys**: `CP_SECRETS_KEYS`, the agent CA, the registry signing key, the GitHub App key, `CP_SESSION_SECRET` | whoever holds them can read secrets, impersonate hosts or push images |
| **The hosts** | a container escape is root on a machine that runs other tenants |
| **Availability** of the API, the edge and deploys | one tenant must not take the platform down for the rest |

## 2. Who might attack, and from where

| Actor | Starts with | Wants |
|---|---|---|
| **Anonymous internet client** | the edge, the sign-in pages, the webhook and hook URLs, the registry token endpoint | to get in, to guess a credential, to cost us money |
| **Customer (member of an organization)** | a role in one organization, a CLI or API key | to reach another organization's data, or the host |
| **Customer's code** | it runs in a build container, then in a service container | to escape, to scan the network, to reach the cloud metadata address, to starve neighbours |
| **A stolen API key, session or deploy hook** | whatever that credential allows | to do it quietly, and to keep doing it |
| **A compromised host** | the agent's certificate and everything on that machine | to read other tenants' data through the control plane |
| **A malicious or careless operator** | shell access to a role | out of scope: an operator is trusted, but their actions are in the audit log where the API made them |

## 3. Trust boundaries

```
 internet ──► edge ───────────► service containers (customer code, per-group network, host-local port)
    │          │
    │          └─ route table, read from the database; TLS certificates for verified domains only
    ├──► api  ── login, API (JWT / API key / cookie) ── PostgreSQL ── object storage (S3)
    │     │
    │     ├──► gateway (gRPC, mutual TLS) ◄──────────── agent on each host ──► Docker
    │     └──► registry token endpoint ───────────────► registry ◄── builders
    └──► webhooks (GitHub, signed)         worker ──► BuildKit (one rootless container per build, no route to the platform)
```

The boundaries that matter, and who is trusted on each side:

1. **Internet → api, edge:** nobody is trusted. Credentials are checked on every request; rate limits apply (section 5.13).
2. **api → agent (gateway):** the host is trusted to be *itself* and no further. Every message from an agent is attributed to the host whose certificate signed the session, and each reference in it (an app name, a volume, a log line) is looked up *for that host* in the database.
3. **Customer code → everything:** nothing from a container is trusted. Containers run unprivileged on their own network, and builders have no route to the platform.
4. **Role → role** (api, worker, edge): they share the database and the object store. A compromised worker can read what builds read; it cannot read secrets unless it also holds `CP_SECRETS_KEYS`, and the worker role does not need it.

## 4. Assumptions we make

- TLS terminates where the configuration says (`CP_EDGE_TLS`, a load balancer in front of the api). The api role is not meant to face the internet without TLS: cookies are `Secure` unless `CP_ALLOW_INSECURE_HTTP` is set, which only development should do.
- The operator keeps `CP_SECRETS_KEYS`, the CA directory and the registry key outside the database and out of backups of it (section 7.1).
- Hosts run only this agent and the containers it starts. A host shared with other workloads is not covered.
- PostgreSQL and the object store are reachable only from the roles.
- The identity provider (transform-identity) is honest and signs tokens correctly.

## 5. Threats and what answers them

### 5.1 Sign-in, sessions and API credentials
- **Forged or replayed token.** Bearer tokens are verified locally against the provider's keys (RS256/ES256 only; issuer, audience, expiry and scope required). An API key is introspected and cached for 60 s, so a revoked key works for at most that long.
- **Cookie CSRF.** An `Authorization` header never falls back to a cookie. Cookie requests that change state must carry the per-session CSRF header and a matching `Origin`.
- **Guessing credentials.** Requests that arrive with bad credentials are counted per client address; past the limit the address is refused *before* its credentials are looked at (`auth_fail`, 30 a minute, burst 10). All token failures return the same body.
- **Account takeover by sign-in replay.** Login state is a sealed, short-lived cookie bound to the browser.
- **Personal access tokens.** 190 random bits after `trf_pat_`, shown once, stored as a SHA-256 hash and looked up by it; an
  expired, revoked or malformed token, or one whose account is disabled, is refused like any bad credential (so the `auth_fail`
  limit applies). A token scoped to one team gets 404 for every other, exactly as a non-member does; it cannot create a team,
  mint tokens, link or unlink sign-in methods or delete the account (those need a sign-in). Its value never reaches a log or
  the audit log. *Residual:* a token is a bearer credential; whoever holds it acts as its owner within its scope until it
  expires or is revoked.

*Held by:* `tests/integration/api` (auth, login, rate limit), `tests/unit/auth`.

### 5.2 Tenant isolation in the API
- Every query is scoped by the organization the *caller's role* was resolved for, not by an id in the request. Reading another organization's service, build, log, metric, event, disk or deploy hook returns 404.
- Roles are checked per operation: viewer reads, developer deploys, edits variables and opens a shell, admin manages members, domains and deploy hooks. Platform administration (`hosts`, plan assignment) is a separate flag.
- Pagination and filters are bounded; list endpoints never take an organization id from the body.

*Held by:* the role matrix in `tests/integration/api/rbac_test.go` and the cross-organization cases of each feature's tests.

### 5.3 Secrets
- Variables are sealed per organization with a data key, which is wrapped by the key ring in `CP_SECRETS_KEYS`. The database alone does not reveal a value. Secret values are write-only: the API never returns them.
- Values never go to the audit log, events, logs or error messages (the audit log records key names). Build and runtime logs pass through a redactor that masks the values of variables set as secret.
- **Residual:** a service's own process can print its secrets; redaction masks exact values, it does not understand transformations (base64, partial prints).

### 5.4 Source code and builds
- A build runs the customer's Dockerfile: it is **arbitrary code**. Each build gets its own sandbox with CPU, memory, disk, process and time limits, and no route to the platform: not to the database, the control plane, the registry's private side, other builders, or the host and metadata addresses (every egress route class is tested, on both sandboxes). `CP_BUILD_SANDBOX` picks the sandbox: `docker` (default; a rootless BuildKit container) or `firecracker` (a microVM per build).
- GitHub installation tokens handed to the build are scoped to read contents only, and are separate from the ones the control plane uses to write checks.
- A build's output is read back as an image digest or an archive hash, never run by the control plane.
- Archives are validated (path escape, symlinks, size caps) before use.
- **The microVM sandbox** (`firecracker`): the build runs in BuildKit, as root, inside a Firecracker guest with its own kernel: a read-only root filesystem, one scratch disk (the plan's disk limit, memory-backed), one network card and one vsock port, and no other device. BuildKit's client reaches BuildKit through that port only. The guest cannot see the worker's machine, only a point-to-point link to the container that carries its traffic. Its process limit is a cgroup inside the guest; its memory is the guest's RAM; its CPUs are vCPUs. The guest's own kernel and root image are pinned by checksum in `deploy/microvm/Dockerfile`, and nothing is fetched at run time. A flaw in BuildKit, runc or the guest kernel is a flaw in a guest that holds one build's source and nothing else.
- **What encloses the VMM:** Firecracker runs in a throwaway container with **no capabilities and no way to gain any** (`cap-drop ALL`, `no-new-privileges`), as an unprivileged user, with a read-only root, no host mount and no Docker socket, only `/dev/kvm` and `/dev/net/tun` passed in, and memory, CPU and process limits. The container's network is closed from outside, before the VM exists: a short-lived helper that shares its network namespace (the only thing that ever holds `NET_ADMIN`) adds the same prohibit routes the Docker builder gets (private, loopback, link-local and metadata, reserved, the host, other builders), the translation for the VM's address, and the tap device last; the runner waits for the tap device, so there is no moment of open access. The helper is gone before the build starts. The VM's traffic is translated, so it reaches the public internet and nothing else; a VM cannot change a route, because the container that holds them is not its own.
- **Residual (accepted):** the worker needs the Docker socket, which is root on its host. With the `docker` sandbox the builder runs with `seccomp=unconfined` and `apparmor=unconfined` because rootless BuildKit needs user namespaces, so a BuildKit or kernel escape reaches the worker's host. With the `firecracker` sandbox an escape needs a Firecracker (or KVM) flaw on top, and lands in a capability-less, unprivileged container; the Docker socket stays the worker's own. Run workers on **dedicated machines** that hold nothing else, and give them `/dev/kvm` when they use the microVM sandbox (hardware virtualization, or nested virtualization in a cloud VM, which adds its own exposure to the cloud's hypervisor).

### 5.5 Agent gateway and hosts
- Agents connect with mutual TLS under a CA the operator creates. A host's certificate is bound to its record; re-enrolling a host (`hosts enroll --rotate`) revokes the previous certificate, and `hosts disable` refuses it at once.
- A host may only act on apps placed on it: logs, metrics, container events, volume usage and command results are matched against `this host + this app` in the database, and anything else is counted and dropped.
- Commands to a host wait in a durable outbox sealed with a key derived from `CP_SESSION_SECRET`; a capability the agent did not advertise is never sent to it.
- **Residual:** a compromised host can lie about *its own* tenants' containers (metrics, logs, state) and read their data and secrets, because it runs them. It cannot name another host's apps.

### 5.6 Customer containers
- Dropped capabilities (`NET_RAW`, `MKNOD`, `SYS_CHROOT`, `AUDIT_WRITE`, `SETFCAP`), `no-new-privileges`, memory without swap, a process limit, CPU shares, and a per-group network. Published ports bind to the host's private address, not to all interfaces. Names, labels and mount paths from the control plane are validated by the agent before Docker sees them.
- The agent only touches containers, networks and volumes that carry its managed label. It removes a volume only on an explicit `RemoveVolume`, and never one that is in use.
- **Residual (accepted):** containers share the host kernel. A kernel exploit breaks isolation. Do not put mutually hostile tenants on the same host without a stronger sandbox (gVisor, Kata) under the Docker runtime.

### 5.7 The edge and custom domains
- A hostname routes only if it is a platform subdomain or a custom domain **verified** by a DNS TXT record; the first verified claim wins and a squatter's later claim fails. On-demand TLS issues certificates only for hostnames in the route table, so an attacker cannot make us request certificates for arbitrary names.
- The router adds its own `X-Forwarded-For` and does not trust a client's unless `CP_EDGE_TRUST_FORWARDED` is set (only behind a load balancer you control). Header sizes and response times are bounded.
- The number of custom domains per organization is a plan limit (`max_domains`), because each asks a certificate authority for a certificate.
- **Per-tenant limits:** before a request is proxied, the router checks the organization's plan (`edge_requests_per_sec`: Hobby 20, Pro 200, Scale 2000, burst twice that) and the client (`CP_EDGE_CLIENT_PER_SEC` per address and hostname, default 100). A refusal is a 429 with `Retry-After`, counted as `kind="limited"` and in the tenant's own metrics. The plan's rate is divided by the number of routers alive (the api says how many in the reply to each report), which is exact under an even balancer and errs towards refusing a little early otherwise. A router keeps the last count it was told; before its first report it assumes it is alone, so it is then more permissive, never stricter. The client is the connection's address, or the last `X-Forwarded-For` entry only with `CP_EDGE_TRUST_FORWARDED`; what a client writes first in that header is never used.
- **Residual:** one upstream cannot be made to serve another tenant's hostname. The limits keep a tenant from using more than its share of requests, but not of CPU per request or of bandwidth; a flood of connections or bytes is for the front load balancer and the network provider. Limits are per router process, so a plan rate is only held across routers by the division above.

### 5.8 Webhooks (GitHub)
- The body is limited and its HMAC is checked in constant time before anything is parsed; a bad signature gets a bare 401. Deliveries are deduplicated by id.
- A push is attributed to the repository's installation, so one organization's repository cannot trigger another's deploy.

### 5.9 Shell (a terminal in a running container)
A shell is remote code execution as the service's user, by design. It is the most dangerous feature a developer role has, so:
- **Who:** the `developer` role or above, and the plan must include `shell`. Viewers cannot. This is checked when the ticket is requested and again when the connection opens.
- **How:** a request for a ticket returns a single-use ticket valid for 30 seconds, bound to the user, the service environment, one instance and the **credential that asked for it** (the API key, the session or the exact bearer token). It is stored hashed, spent atomically, and never printed by the CLI. The WebSocket must come from the platform's own origin.
- **What it reaches:** only a container of that service environment on its host. The command runs with the container's own isolation (same user, capabilities and limits), so a shell is no more powerful than the service itself; it can read that service's secrets, because the service can.
- **Limits:** at most four sessions per app, an idle timeout and a total time limit, an output rate limit, and caps on the number and length of arguments.
- **Record:** the audit log and the service's events record that a shell was opened and closed, by whom, on which instance. **What was typed or printed is never stored**, logged or put in an event.
- **Residual:** a developer with a shell can read their service's environment and copy data out. That is the trade the plan flag exists for; the audit entry is the control.

*Held by:* `tests/integration/deploy` shell tests (role and plan gates, ticket reuse, a ticket spent by a different credential, expiry, output never stored); mutation checks on each.

### 5.10 Deploy hooks (a URL that deploys)
- **The URL is the credential**, so it is treated like a password: 256 random bits, stored only as a hash, shown once at creation, never written to the audit log, events or logs (the access log records the route pattern, not the path), and revocable at once.
- A request with a malformed or unknown token gets the same 404 as a revoked one, so tokens cannot be probed for existence. Lookups are by hash.
- A hook can do exactly one thing: deploy its own project's environment, optionally at a commit of that branch and for named services. It cannot read anything and cannot change settings.
- Abuse limits: a hook may fire once every few seconds (`hook_rate_limited`), an address that sprays unknown tokens hits the `anon` limit, and a project may have only `CP_MAX_DEPLOY_HOOKS` (default 20).
- **Residual:** a URL in a CI system's logs or a browser history is as good as the secret. Anyone with it can trigger deploys (not choose code outside the branch) until it is revoked. Rotate by creating a new hook and revoking the old.

### 5.11 Log ingestion (what agents ship)
- Lines arrive over the mutually authenticated gateway, are attributed to a service environment *on that host*, and are stored under that organization only.
- A host may add 3000 lines a second (`CP_AGENT_LOG_LINES_PER_SEC`) and a batch holds at most 2000. Excess is dropped, counted (`cp_runtime_log_lines_total{result}`), and a visible `[transform]` line says lines were lost, so a noisy service cannot fill the database or hide that it did. Lines older than the retention window are refused.
- The agent masks secret values before shipping, and the stored text is searched by substring only, with the search term passed as a query parameter (LIKE wildcards escaped), never spliced into SQL. Log text is untrusted: the CLI strips control sequences before showing it to a terminal.
- Storage is bounded by the plan's `log_retention_days`; days are archived to object storage and then dropped.
- **Residual:** one noisy tenant can use up its host's line budget and starve its neighbours on that host of *log* delivery (not of running). The per-app cap in the agent limits it.

### 5.12 The edge metrics path (request counts from the router)
- `POST /internal/edge/metrics` requires `Authorization: Bearer <token>`. Each router has a token of its own (`transform-cp edges add`, 256 random bits, only a SHA-256 hash is stored, looked up by hash); a revoked or unknown token is a plain 401, and a client that keeps sending bad ones is refused before its token is checked (the `auth_fail` limit). A router's reports are limited to two a second. The old shared `CP_EDGE_INGEST_TOKEN` is still accepted (compared in constant time) until `CP_EDGE_INGEST_LEGACY=false`; each such report is counted (`cp_edge_ingest_legacy_total`, alert `EdgeLegacyToken`). The endpoint should still not be reachable from the internet (route it only on the internal network).
- A report is believed no further than the token: every service environment id must exist, the organization comes from the database and not from the report, the timestamp is ours, counts are clamped, and a batch is at most 2 MiB and 5000 items.
- **Residual:** anyone with a router's token (a compromised router) can inflate or zero any service's request counts, and can claim to be alive, which makes the other routers' shares of every plan rate smaller (at most as many routers as are registered). Revoke it (`transform-cp edges revoke`) and the token stops working at once. Metrics are informational; they gate nothing, but the live count feeds the request limits. Not done: mutual TLS for routers, as agents have.

### 5.12a The request log (one record per request, from the router)
- `POST /internal/edge/requests` authenticates exactly like the metrics report (5.12), on a rate bucket of its own. A batch is at most 16 MiB on the wire (gzip), 64 MiB expanded and 20,000 records; every field is clipped, the organization comes from the database, the router's name from its `edges` row, and times older than two days are refused (newer than five minutes ahead are taken as now).
- **What is kept** (`edge_requests`, `internal/requestlog`): time, host, path, a route pattern, method, status, duration and time to first byte, bytes, cache result, the client's address, country and network when known, the user agent and a bot classification, the referrer, the five `utm_*` query parameters, the router, the firewall decision. **Never** another query parameter, a header, a cookie or a body. The client address is kept raw because firewall traffic and persistent actions show it; it leaves with the rest of the row when the plan's observability retention (`metrics_retention_days`) ends. Days older than `CP_REQUEST_LOG_RAW_DAYS` are thinned to a weighted sample.
- Reads are always scoped by organization (and service environment) in the SQL, never filtered after the fact; a grouping dimension is chosen from a fixed list, never interpolated from the request.
- **Residual:** a compromised router can write records for any existing service environment (they show in that tenant's observability and analytics) until its token is revoked; the tenant's billing and limits do not depend on them.

### 5.12b Billing
- **Card data** never reaches the control plane or the dashboard: with an external provider the browser is sent to the provider's
  hosted pages, and only the brand, last four digits and expiry come back.
- **The provider's webhook** (`POST /webhooks/billing`) is believed only with a valid HMAC-SHA256 signature over the exact body
  under `CP_BILLING_WEBHOOK_SECRET` (compared in constant time); without the secret nothing is accepted, and a bad signature counts
  against the `auth_fail` limit. A valid event can move a team between plans: the secret is as sensitive as the provider's account.
- **Who:** billing details and invoices are for admins, changing them (checkout, cancel, the spend limit) for owners.
- *Residual:* with the manual provider, plans are changed by owners without payment; the operator must reconcile the open invoices.

### 5.12c Outgoing webhooks
- **Server-side request forgery.** A team chooses the address the control plane posts to. Registration takes https only and
  refuses address literals and names (`localhost`, `*.internal`) on private networks; every delivery checks each address it
  dials after resolution (so DNS rebinding cannot pass), dials directly rather than through a proxy that would hide the
  destination, follows no redirect, reads at most 64 KiB of the answer and records only its status. `CP_WEBHOOK_ALLOW_PRIVATE`
  turns the check off and is for platforms whose receivers are on their own network.
- **Signing secrets** are random (`whsec_` and 32 characters), shown once, sealed with the team's data key and bound to the
  webhook's id; the API shows the last four characters only. A receiver verifies the HMAC over the exact body; the body has
  the delivery id and time so it can refuse replays.
- **What leaves:** ids, names and short messages of the team's own events, never secrets. Addresses may carry a token in their
  query, so the audit log and the operator log name the host only, and delivery errors never include the address.
- **Load:** 10 webhooks a team, 8 deliveries in flight, 10 s each, five attempts in all.

### 5.12d Deployment protection
- **What it is:** access control for previews, not for production and not for data the service itself must protect. A
  service that holds secrets still needs its own authentication.
- **Forgery:** every token (cookie, members request and answer, link) is an HMAC under a key derived per purpose from the
  platform's edge key and bound to one hostname and an expiry; a token for one host or purpose is refused for another.
  The edge key is in the database: anyone who can read `platform_keys` can admit themselves to every protected preview.
- **Passwords:** argon2id (19 MiB, 2 passes) at rest; checked by the routers, which limit guesses per client and hostname.
  A cookie carries a tag of the hash that admitted it, so changing the password ends every session it opened.
- **Members:** the api checks the dashboard session and the membership of the team named in the router's signed request,
  then sends the browser only to the hostname that request named. Removing a member does not end a cookie already
  given (at most 12 hours).
- **Links:** bearer secrets; anyone holding one gets in until it expires. Turning links off revokes all of them, and turning
  them back on uses a new key. The link parameter is removed by a redirect so it does not stay in the address bar.
- **The service never sees** the protection cookie: the router removes it before forwarding.

### 5.12e Tenant firewall
- **Rules are tenants' code paths at the router:** conditions are compiled with RE2 (linear time) and checked when saved;
  a configuration has at most 500 rules and 5,000 address entries, and the plan's own caps.
- **The browser check** stops simple automation, not a determined attacker with a headless browser; it is 16 bits of work
  per hour per client and hostname. Its cookie is bound to the client address and hostname and signed with the edge key.
- **Rate-limit state** is per router and in memory: a restart forgets counters, and a client spread across routers may
  get each router's share. Persistent actions are kept in the database and apply on every router.
- **Reports from routers** (`POST /internal/edge/firewall`) need a router token and are checked (type, action, at most 7
  days, the service environment must exist); a router can still keep a client out of a tenant's site, as it already can
  by refusing to serve it.

### 5.12f CDN
- **Cache poisoning and leaks:** only responses a service marks for shared caches are kept, never one that sets a cookie,
  varies by anything but encoding, or answers a request with `Authorization`; keys include the service environment, the
  host and the full path with its query, so one tenant's entries can never answer another's hostname.
- **Rewrites to other origins** are fetched by the router, so they are guarded like webhooks: public addresses only after
  resolution, no proxy, and the visitor's cookies and `Authorization` are not forwarded.
- **Memory:** the cache is bounded in bytes and least recently used entries go first; one entry is at most 4 MiB.

### 5.12g Trace ingest
- **Tokens** only let an app add spans to one service environment; they are readable by every member (the tracing page
  shows them) and cannot be revoked one by one: deleting `platform_keys` row `tracing` and restarting the api replicas
  makes new tokens for everyone. A wrong token counts against the `auth_fail` limit.
- **Size:** 8 MiB on the wire, 32 MiB expanded, 10,000 spans, 64 attributes of at most 1 KiB each per span.

### 5.12h Blob stores
- **Credentials:** blob tokens are kept as SHA-256 hashes and shown once; S3 secrets are sealed with the organization's data
  key (SigV4 needs them to check a signature) and shown once; a connection's token and secret reach services only as
  secret variables. A token or key works for one store only; revoking is immediate.
- **Public stores** serve their objects to anyone with the address; listings still need a token.
- **Paths:** object names are checked (no `..`, no empty segment) and every key is under the store's own prefix in the
  platform's storage, so one store cannot reach another's bytes.
- **SigV4:** the date must be within 15 minutes; with `aws-chunked` bodies only the request's signature is checked, not
  each chunk's, so a body could be altered on the wire without TLS.
- **Size and abuse:** 5 GiB an object, the plan's storage, and its monthly operation and transfer counts.

### 5.12i Sandboxes
- **What runs:** anything a developer (or the agent they gave a sandbox to) types. A sandbox is a container, not a
  virtual machine: it shares the host's kernel. It keeps eight capabilities (none of `NET_RAW`, `SYS_ADMIN`,
  `SYS_PTRACE`, ...), cannot gain privileges, has an init, and the size and process limits of its plan. Hosts that need a
  stronger boundary run sandboxes under gVisor (`AGENT_SANDBOX_RUNTIME=runsc`) or run no sandboxes
  (`AGENT_SANDBOXES=false`), and placement then avoids them.
- **Neighbours:** a sandbox joins its organization's sandbox network: other organizations' containers and its own
  organization's services are on other networks. It reaches the internet (to clone, to install packages), so it can do
  what any client on the internet can; egress is not filtered.
- **Variables:** secrets are sealed with the organization's data key and opened for each command or shell only; they are
  never put in the container's own environment, never returned, and not written to the sandbox's log. Credentials in a
  repository address are masked in the log; the address itself is shown to the organization's members as it was given.
- **Ports:** only the ports asked for are published, on the host's private address, and served by the routers at
  names made from the sandbox's id; anyone with the address can reach them while the sandbox runs.
- **Snapshots** are kept in the organization's registry repository, pushed and pulled with tickets that name only it.
- **Lifetime:** the plan's longest time, extensions included; the `sandboxes` task stops one whose time is up even if
  the replica that started it is gone, and a stopped sandbox's container is removed.

### 5.13 Denial of service and abuse
- **Request rates** (`internal/ratelimit`; per process, or shared by every api replica through Redis when `CP_REDIS_URL` is set): `anon` (sign-in, token endpoint, hooks; per address), `api` (per user), `heavy` (deploys, imports, shell tickets, settings, domains; per user), `auth_fail` (per address). A refused request is `429` with `Retry-After`, and counted in `cp_rate_limited_total{class}`.
- **Quotas by plan:** services, instances, instance types, disk size, concurrent builds, **builds per day** and **custom domains**, with the platform-wide caps `CP_MAX_OWNED_ORGS` and `CP_MAX_DEPLOY_HOOKS`, and a build concurrency per organization so one tenant cannot hold every worker.
- **Bounds:** request bodies (`CP_MAX_BODY_BYTES`), header size, page sizes, log retention, and build limits on source, image, artifact, log, time, memory and disk.
- **Residual:** without `CP_REDIS_URL` the limiter lives in each process, so with N api replicas a client gets N times the allowance; with it, the buckets are shared (a script in Redis, so the check and the spend are one atomic step, timed by Redis's clock). A process always keeps a local bucket of the same size in front, so a flood is refused without a round trip, and **if Redis fails requests are allowed under that local limit** rather than refused (`cp_rate_limit_store_errors_total`, alert `RateLimitStoreDown`): the platform stays up and is only as strict as one replica. Behind a load balancer, set `CP_TRUSTED_PROXIES` to the balancer's addresses, otherwise every client appears to be the balancer and shares one `anon` bucket. There is no limit on the edge itself; use the front load balancer for that. Volumetric floods are for the network provider.

### 5.15 Organization suspension and retention
- **Suspension** (`POST /orgs/{org}/suspend`, platform administrators only, a reason is required, audited and on the timeline). It is enforced where requests enter, not in each handler: `requireOrg` refuses every request that is not a read from a suspended organization's members (`403 org_suspended`, whatever their role; platform administrators who are members may still act, to clean up), the routers answer 503 for all its hostnames (the table is reloaded at once through a notification), a push is recorded as ignored and builds nothing, a deploy hook answers 403, the deployer skips a deployment planned before the suspension, queued builds end and workers cannot claim a build of a suspended organization, and open shells are closed within five seconds on whichever replica holds them (they look for the suspension themselves). Reads still work, so members can see why.
- **Residual:** containers keep running (a deliberate choice: resuming is instant and nothing is lost), so a suspended tenant's workload still uses the host until stopped by hand; it receives no traffic through the routers but can still make outbound connections. The reason is shown to the organization's members, so it must not hold anything private.
- **Retention** (`internal/retention`): rows are copied to object storage in batches of 5000 (gzipped JSON lines, indexed in `archive_batches`) and then deleted **by the ids that were copied**, so a run that stops anywhere loses nothing and a repeated batch replaces its own object. With no object storage, nothing is deleted unless `CP_RETENTION_WITHOUT_ARCHIVE=true`. A plan that says nothing (0 or no key) keeps its history. One replica runs at a time (an advisory lock). **Residual:** the archive is a second copy of data we said we would delete, held in a bucket the platform cannot list or purge; the operator owns its lifecycle (section 8).

### 5.14 Persistent disks
- A volume is mounted only into the service it was made for, on the host that holds it. The agent refuses a volume that does not carry its managed label, and removes one only on an explicit command from the control plane's janitor after the retention period.
- A deleted service's data waits `CP_DISK_RETENTION` (7 days) before removal, so an accidental delete can be undone.
- **Residual (accepted):** the limit is soft: a service can fill the host's disk, and a host's disk metric is the only guard. A fresh volume is owned by root. A hard quota needs a filesystem with project quotas.

## 6. Data we keep, and for how long
| Data | Where | Kept |
|---|---|---|
| Accounts, organizations, membership, projects, deployments | PostgreSQL | until the project or the organization is deleted (`deleteProject`, `deleteOrg`): gone for the API at once, its rows, files, disks and containers within minutes (a day at most for a host that is away) |
| Registry images (builds, sandbox snapshots) | the registry | until the registry's garbage collection, after the build, snapshot, project or organization is deleted |
| Timeline events and deployment events | PostgreSQL, then object storage | the plan's `event_retention_days`; older rows are archived (`archive/<org>/<table>/...`), then deleted |
| Audit log | PostgreSQL, then object storage | `CP_AUDIT_RETENTION` (400 days), then archived and deleted |
| Host events | PostgreSQL, then object storage | `CP_HOST_EVENT_RETENTION` (90 days), then archived and deleted |
| The archive itself | object storage (`archive/...`, indexed in `archive_batches`) | until you delete it: give the bucket a lifecycle rule for how long copies may be held; `transform-cp archive get` reads it |
| Environment variables | PostgreSQL, sealed | until unset or the service environment is deleted |
| Runtime logs | PostgreSQL partitions, then object storage | the plan's `log_retention_days` |
| Build logs | object storage | with the build |
| Metrics | PostgreSQL rollups | the plan's `metrics_retention_days` |
| Disk contents | the host's Docker volume | until deleted; then `CP_DISK_RETENTION` |
| Shell sessions | audit entry and event only (who, when, which instance) | with the audit log |

## 7. Operational duties the design leans on
1. **Back up the keys separately from the database** (runbook: "What a backup must also contain"). A database backup without `CP_SECRETS_KEYS` loses every variable; a key without the database restores nothing; both in one place defeat the sealing.
2. **Rotate** secrets keys, host certificates and the registry key on a schedule and after any suspected leak (runbook: "Rotating keys").
3. **Watch the alerts.** `CredentialGuessing`, `JobsDiscarded`, `HostOffline` and `BuildQueueStuck` are the early signs of the problems above (`deploy/observability/alerts.yml`).
4. **Keep workers and hosts patched**, and workers on their own machines.

## 8. Known gaps and what would close them
| Gap | Consequence | Would close it |
|---|---|---|
| Containers share the host kernel | a kernel exploit crosses tenants on one host | a sandboxed runtime (gVisor, Kata) in Docker, or one tenant per host |
| Disk limit is soft | a service can fill its host's disk | XFS project quotas (`XfsQuotaDriver`) |
| The archive does not expire | copies of expired rows, which hold actor ids and what was done, stay in object storage until the bucket's own lifecycle rule removes them | a lifecycle rule on `archive/`, set by the operator (the platform cannot list or delete there) |
| Suspension leaves containers running | a suspended tenant's workload keeps using CPU and network until stopped | stop services individually or disable the host (see the runbook); a kill switch per organization is not built |
| Routers do not use mutual TLS | a stolen router token can falsify counts and the live-router count until it is revoked | mTLS for routers like the agents |
