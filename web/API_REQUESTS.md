# What the dashboard needs from the control plane

> **The contract lives in [`control-plane/api/openapi.yaml`](../control-plane/api/openapi.yaml)**, and a readable version of
> it, one section per area with every field, role, plan gate and a `curl` example, in
> [`control-plane/api/API_REFERENCE.md`](../control-plane/api/API_REFERENCE.md). Every request the dashboard makes is in the
> spec, and **the control plane serves every operation in it** (none is planned any more; `control-plane/PLAN.md`, Round 5,
> says how each was built). This file keeps the **reasoning behind** them (what each number means, what the mock invents, what
> the edge routers record). Where the two differ, the spec wins.
>
> Uploads to a blob store send the file itself (`PUT .../stores/{id}/blobs?pathname=...&content_type=...`, body
> `application/octet-stream`, through `putFile` in `src/api/client.ts`), so the store holds its bytes. The JSON form of
> `putBlob`, which records an object without bytes, is no longer used by the dashboard.

This began as a handoff for whoever worked on `control-plane/` next. The dashboard (`web/`) was built against an in-browser
mock (`web/src/api/mock/`, run with `npm run dev:mock`), and everything the mock served that the real API did not was listed
here with the exact contract the dashboard already called. All of it is now served by the control plane; the sections stay as
the record of why each contract is what it is.

Status of each item:

| # | Item | Status |
|---|------|--------|
| 1 | Org usage (`GET /api/v1/orgs/{org}/usage`) | Served |
| 2 | Create New: Deployment, Domain, Environment Variable | Uses existing endpoints (documented below so they are not broken) |
| 3 | "Mock role" switcher | Development-only, mock mode only |
| 4 | Per-person notification inbox (read and archive marks) | The bell keeps them in the browser |
| 5 | Places where the mock invents behaviour the spec leaves open (list in section 5) | Checked: the control plane's tests hold each to the spec |
| 6 | The platform areas (section 6) | Served, every operation |

---

## 1. Org usage: `GET /api/v1/orgs/{org}/usage`  (needed)

### Why
The Usage page (`web/src/features/org/usage.tsx`) shows the plan's limits (`GET /api/v1/orgs/{org}/plan`). It also draws a
**meter** for each limit that has a count, such as "Services 3 / 25". There is no endpoint that says how much is used,
so the dashboard calls this one. While the call fails (404 today), the Usage page falls back to plain limits and
shows "Current usage isn't available from this control plane yet". Nothing breaks.

### Contract (add to `control-plane/api/openapi.yaml`)
Role: **viewer** (same as `GET .../plan`). Read-only, no side effects, safe to cache for a few seconds.

```yaml
  /api/v1/orgs/{org}/usage:
    parameters:
      - $ref: "#/components/parameters/OrgSlug"
    get:
      operationId: getOrgUsage
      tags: [orgs]
      summary: What the organization uses now, to compare with its plan's limits (viewer)
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: { $ref: "#/components/schemas/OrgUsage" }
        default: { $ref: "#/components/responses/Problem" }
# components/schemas:
    OrgUsage:
      type: object
      required: [services, instances, domains, builds_today, concurrent_builds, largest_disk_bytes, as_of]
      properties:
        services:           { type: integer, minimum: 0, description: "Active services (what `max_services` caps)" }
        instances:          { type: integer, minimum: 0, description: "Instances desired across active services (what `max_instances` caps)" }
        domains:            { type: integer, minimum: 0, description: "Custom domains; the platform's own names do not count (what `max_domains` caps)" }
        builds_today:       { type: integer, minimum: 0, description: "Builds started in the last 24 hours (what `builds_per_day` caps)" }
        concurrent_builds:  { type: integer, minimum: 0, description: "Builds running right now (what `concurrent_builds` caps)" }
        largest_disk_bytes: { type: integer, format: int64, minimum: 0, description: "Size of the biggest single disk. `disk_max_gb` caps one disk, not the total" }
        as_of:              { type: string, format: date-time }
```
Field names and types must match exactly: the dashboard reads them as `OrgUsage` in `web/src/api/org.ts`.

### Where the numbers already exist
Each counted quantity is already checked when a plan limit is enforced (`internal/entitlements`, `Checker.Limit`), so the
counting queries exist or are a small variation:

| Field | Existing query / code | Notes |
|-------|----------------------|-------|
| `services` | `CountActiveServices` (`store/queries/lifecycle.sql`) | Used by `pipeline/resolve.go` for `LimitServices` |
| `domains` | `CountOrgCustomDomains` (`store/queries/edge.sql`) | Used by `api/handlers_domains.go` for `LimitDomains` |
| `builds_today` | `CountBuildsInLastDay` (`store/queries/github.sql`) | Used by `pipeline/resolve.go` for `LimitBuildsPerDay` |
| `concurrent_builds` | `CountRunningOrgBuilds` (`store/queries/builds.sql`) | Used by `server/worker.go` |
| `instances` | **new query**: sum of desired instances over active service environments | `compute/check.go` checks `LimitInstances` per service only, so no org-wide sum exists yet; find where a service's instance count is stored (service settings / `GetServiceEnvInstances`) |
| `largest_disk_bytes` | **new query**: `max(size_bytes)` over the org's volumes that are not removed | `volumes` table (`org_id`, `size_bytes`; queries in `store/queries/volumes.sql`) |

Suggested handler: `internal/api/handlers_plans.go` (next to `GetOrgPlan`), using `s.requireOrg(ctx, req.Org, auth.RoleViewer)`.

### Done means
1. `openapi.yaml` has the operation and schema above; `make gen` (in `control-plane/`) is run so `apigen` compiles.
2. A Go test (in `control-plane/tests/`, per the repo's test rule) covers: viewer can read it; another org's slug is a 404; counts match
   after creating a service, a custom domain and a build; `instances` and `largest_disk_bytes` are 0 for an empty org.
3. In `web/`: run `npm run gen:api` to put `getOrgUsage` in `src/api/schema.d.ts`. You may then replace the hand-written
   `OrgUsage` interface in `src/api/org.ts` with `components["schemas"]["OrgUsage"]`. Nothing else changes.
4. Check by hand: `make dev` in `control-plane`, `npm run dev` in `web`, open `/<org>/usage`. The "isn't available" note is gone and the meters show.

### Not asked for, but worth knowing
- Edge request rate (`edge_requests_per_sec`) has no meter because it is a rate, not a count. If you add a gauge for it, add a field and a meter; do not reuse the fields above.
- The dashboard turns amber at 80% of a limit and red at 100%, the same 80% line as the disk-nearly-full event.

---

## 2. Create New: Deployment, Domain, Environment Variable  (no API work)

The **Create New** menu in the top bar (`web/src/components/app/top-bar.tsx`) opens three sheets
(`web/src/features/create/`). They use endpoints that already exist; this section lists the exact calls so a change to
them is made knowingly. Menu entries are hidden below the role the endpoint needs.

| Sheet | Calls | Role | Behaviour the dashboard relies on |
|-------|-------|------|------------------------------------|
| Deployment | `POST /orgs/{org}/projects/{project_id}/deploy` `{environment, force?, sha?, services?}` | developer | `202 {push_id, sha}`. `services` omitted or empty means every service in the environment. Any problem (for example the 404 `environment_not_found`) has its `detail` shown to the user in the sheet. |
| Domain | `POST /orgs/{org}/service-envs/{id}/domains` `{hostname}` then `POST /orgs/{org}/domains/{domain_id}/verify` | admin | The create response must include `dns` (`txt_name`, `txt_value`, `cname_target`) so the records can be shown. `verify` should answer a failed check with a problem whose `detail` says what is missing; the dashboard shows it as is and lets the user retry. A `402` plan-limit problem is shown as is. |
| Environment Variable | `PATCH /orgs/{org}/service-envs/{id}/env` `{set:[{key,value,secret}]}` | developer | Returns the new `EnvState`. Invalid names return a `422` problem with a `detail`. Secret values must never come back (`value` null). The service redeploys on change (the dashboard says so in its toast). |

The dashboard checks variable names before sending them (`^[A-Za-z_][A-Za-z0-9_]*$`) and hostnames
(`web/src/features/create/domain-sheet.tsx`). The API stays the authority; if its rules differ, make the API's `detail` clear and adjust the dashboard's pre-check.

---

## 3. "Mock role" switcher  (no API work)

When the dashboard runs against the mock (`npm run dev:mock`), the account menu (bottom-left `···`) has a **Mock role**
control (viewer, developer, admin, owner). It only changes what the mock `GET /api/v1/me` returns and what the mock
endpoints allow, so permission-dependent screens can be tried without a second account. It is not shown against a real
control plane, and no API change is needed.

The real API's equivalent already exists: `GET /api/v1/me` returns `orgs[].role`, and the dashboard hides actions the
role can't use (`web/src/lib/roles.ts`). The API still enforces roles itself and answers `403`; the dashboard shows that
problem's `detail`.

---

## 4. Notifications: read and archive marks  (optional API work)

The bell (`web/src/components/app/notifications.tsx`) is built from `GET /orgs/{org}/events` (kinds `deploy.failed`,
`instance.crashed`, `instance.oom`, `instance.unhealthy`, `disk.nearly_full`, `disk.full`, `disk.host_unavailable`,
`org.suspended`) plus the same events over the stream. Which of them a person has read or archived is kept in
`localStorage` under `notifications:<org>` (up to 500 ids each), so it does not follow them to another browser.

If that matters, a per-person mark would need: `PUT /orgs/{org}/events/{id}/mark` `{read?: boolean, archived?: boolean}` and a
`state` on each event for the caller. Nothing else in the dashboard depends on it.

---

## 5. Behaviour the dashboard assumes (phases 3 to 11), to check against the real API

Each of these works against the mock. Where the spec is silent the mock picked something; if the real API differs, adjust the
dashboard at the place named.

| Area | Assumed | Where |
|------|---------|-------|
| Cancel | `POST /deployments/{id}/cancel` and `POST /builds/{build_id}/cancel` exist as in the spec; a finished one answers `409` | `api/service.ts`, `features/deployments/actions.tsx` |
| Runtime logs | `deployment_id` narrows stored logs only; `cursor` pages forward, so "Load older" uses `until` set to the oldest line's time; `level` is not a parameter (filtered in the browser) | `api/hooks.ts`, `features/logs/runtime-logs.tsx` |
| Log follow | `follow=true&since=now` keeps the response open; the dashboard reopens from the last line after a drop | `lib/stream.ts` |
| Metrics | `restarts`, `status_3xx` and the `instance` parameter exist; the browser computes p95 from the returned points | `lib/metrics.ts`, `features/metrics/` |
| Disk | `DELETE .../disk` answers `409` while a disk is attached; admin only | `api/service.ts`, `features/disk/disk.tsx` |
| Shell | ticket from `POST .../shell-tickets`; the WebSocket path is the ticket's `path` plus `?ticket=`; first frame is `start` | `lib/stream.ts` (`openShell`) |
| Domains | `DELETE /domains/{id}` returns `204` and refuses the platform name with a `409` problem | `api/org.ts`, `features/domains/domains.tsx` |
| Settings | Keys starting `run.` are shown on Runtime, the rest on General; `file` holds what transform.yaml says when an override replaces it; a save on a deployed service returns a `push_id` | `features/service-settings/` |
| Service lifecycle | `suspend` and `resume` need developer, `DELETE` and `restore` admin; `GET .../service-envs?include_deleted=true` lists deleted ones | `api/service.ts`, `api/hooks.ts` |
| Platform pages (phase 12) | The mock serves two endpoints that do not exist yet; both are described in section 6 | `api/platform.ts`, `api/mock/edge.ts`, `api/mock/platform.ts` |
| Settings change in the mock | adds a deployment with trigger `env_change`; the real one starts a push | `api/mock/service.ts` only |

Things only the mock does: the canned shell (`api/mock/shell.ts`), a custom domain that verifies on the second check, the disk
and domain seeds, and a log line grid that makes paging and following agree.

## 6. Platform areas (phase 12 onward): what the mock invents

The platform pages (observability, traces, firewall, CDN, analytics, speed insights, storage, sandboxes) are planned in
`web/PLATFORM_PLAN.md`. Phase 12 added the shared pieces and two mock endpoints. Neither is in `openapi.yaml`; the dashboard
asks for them as below. Each later phase appends its own endpoints to this section.

### 6.1 Edge request summary: `GET /api/v1/orgs/{org}/service-envs/{id}/edge/summary`

What the edge routers saw for one service environment, for the charts and tables of observability, firewall traffic, CDN
and analytics. The routers already count requests per minute for `metricstore`; this needs the per-request fields below to
be kept (sampled is fine) and aggregated.

Query: `from`, `to` (epoch seconds), `group` (one of `route`, `path`, `host`, `method`, `status`, `ip`, `country`, `as_name`,
`ua`, `bot`, `referrer`, `router`, `cache`), `limit` (default 50, at most 200). A bad `group` or `to <= from` is a `400`.

Reply:

```json
{
  "from": 0, "to": 0, "step": 60, "total": 0,
  "series": [{ "t": 0, "requests": 0, "s2xx": 0, "s3xx": 0, "s4xx": 0, "s5xx": 0, "hit": 0, "miss": 0, "bypass": 0, "bytes_out": 0 }],
  "group": "route",
  "groups": [{ "key": "/v1/orders", "requests": 0, "errors": 0, "cached": 0, "p75_ms": 0, "series": [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0] }]
}
```

Per request the router would record: time, host, path, the route pattern that matched, method, status, latency, bytes in and
out, cache result (`HIT`, `MISS`, `BYPASS`), client IP, country, AS number and name, user agent, bot name and category, referrer
and which router answered. A client IP should be stored hashed or truncated unless the firewall needs it; say which.

### 6.2 What a plan includes: `GET /api/v1/orgs/{org}/platform-limits`

`{ "plan": "team", "limits": { ... } }`. The dashboard shows `used / limit` and locks what a plan lacks (time ranges past
12 hours, notebooks, alerts, redirects, analytics, speed insights). The fields it reads are in `PlatformLimits`
(`web/src/api/platform.ts`): firewall rule, rate-limit, IP-block and bypass counts; routing rules; redirects; notebooks; alerts;
blob stores; sandboxes; `pro_ranges`; `observability_plus`; `analytics`; `speed_insights`. These could instead be new keys of
the existing plan `limits`; the mock keeps them apart so the generated types do not change.

### 6.4 Observability (phase 13): `/api/v1/orgs/{org}/observability/...`

All of it is computed from the per-request records of 6.1. The mock does the same over its fake traffic
(`web/src/api/mock/observability.ts`). `from` and `to` are epoch seconds. A `service_env` narrows to one service
environment; `env` narrows to the environments with that name; neither means every service of the org.

| Endpoint | Body or query | Answer |
|---|---|---|
| `GET summary` | `from, to, group, limit, service_env?, env?` | The 6.1 summary across the services in scope, plus `environments` (the names that exist, for the select). With `group=service` each group carries `ref` (the service environment id) and `project_id`, so a row can open that service; a service with no traffic still has a row. |
| `POST query` | `{metric, agg, by[], filter, service_env?, env?, from, to}` | `{metric, agg, by, from, to, step, ts[], rows[{key{dim:value}, total, values[]}]}`, at most 50 rows, largest first. |
| `GET/POST notebooks`, `GET/PUT/DELETE notebooks/{id}` | `{name, cells[{id, title, query}]}` | A notebook is a name and a list of saved queries. 403 if the plan has none, 409 at the plan's count. |
| `GET/POST alerts`, `PATCH/DELETE alerts/{id}` | `{name, query, window_min, op: gt\|lt, threshold}`; PATCH `{enabled}` | A rule with `state` (`ok`, `firing`, `disabled`) and `value` (the number over the window when last checked). |

- **Metrics** the query accepts: `requests`, `errors` (5xx), `latency` (ms), `bytes_out`, `bytes_in`, `cache_hits`.
  **Aggregations**: only `sum` for counts and bytes; `avg, min, max, p75, p95, p99` for latency. Anything else is a 400.
- **`by`**: up to three of `service, route, path, host, method, status, cache, country, as_name, ua, bot, referrer, router, ip`.
- **`filter`**: ORed groups of ANDed conditions `{attr, op, value}`, `op` being one of `eq, neq, in, nin, contains,
  ncontains, starts, ends, regex, exists` (a list for `in`/`nin` is comma-separated). The dashboard also reads and writes the
  filter as text, e.g. `status:500 route:/v1/orders OR status:429`, in the page's URL; the server only sees the groups.
- **Alerts raise an event.** When a rule goes from not firing to firing the control plane writes an `alert.fired` event
  (`project_id` and `service_env_id` of the rule's service if it has one; payload `{alert_id, alert, summary, value,
  threshold}`). It is *not in the generated `EventKind` yet*: add it, and add it to the notification kinds so it reaches the
  bell. The dashboard already treats it as one (`lib/events.ts`, `lib/notifications.ts`). Rules need a checker that runs at
  least every minute; the mock checks when the list is read.
- **Plan gates** (6.2): ranges past 12 hours and custom queries need `observability_plus`; notebooks and alerts need a
  non-zero count in `limits`.

The Instances page keeps using the existing `GET .../metrics` (CPU, memory, restarts, latency, network per instance); only
the page moved from `/metrics` to `/observability/instances`. The Disks, Sandboxes and Blob rows are placeholders until the
phases that make those resources.

### 6.5 Traces (phase 14): `/api/v1/orgs/{org}/service-envs/{id}/...`

| Endpoint | Query | Answer |
|---|---|---|
| `GET traces` | `from, to` (epoch s), `list=spans\|traces`, `q`, `status, kind, service, span, method, route, path` (comma lists), `limit` (max 200) | `{list, total, items[], facets{status, kind, service, span, method, route, path: {value: count}}}`, newest first. |
| `GET traces/{trace_id}` | | `{trace_id, spans[]}`: every span of one trace. 404 if unknown or past retention. |
| `GET tracing/config` | | `{endpoint, protocol, token}`: where to send OTLP/HTTP and the bearer token that lets it. |

- **Span**: `{trace_id, span_id, parent_id|null, name, service, kind: server|client|internal|producer|consumer,
  status: ok|error, start (epoch ms), duration_ms, attributes{}}`. The root span (no parent) carries `http.method`,
  `http.route`, `url.path` and `http.status_code`; the traces list is built from it.
- **`list=traces`** returns one row per trace: `{trace_id, start, method, route, path, status_code, duration_ms, span_count,
  error}`; `error` is true if any span errored.
- **Facets** count the window's spans (or traces) after `q` but *before* the facet filters, so a filter list still shows
  what else could be picked.
- **`q`** is `service:postgres status:error duration>100 checkout`: words ANDed; `key:value` for `span, route, path`
  (contains) and `service, method, kind, status` (exact); `duration>N` / `duration<N` in milliseconds; a bare word is a
  substring of the span name, route or path. An unknown key is a 400 with a message the page shows.
- **Ingest** is OTLP over HTTP at `endpoint`, authenticated by the token. Retention should follow the plan (the Environment
  filter of Vercel's page is left out: a service environment already is one).
- The "View logs for this trace" button opens Logs with `since`/`until` set to the trace's window (a second either side);
  linking spans to log lines by trace id would be better and needs the log lines to carry it.

### 6.6 Firewall (phase 15): `/api/v1/orgs/{org}/service-envs/{id}/firewall/...`

Changes are **staged**: the dashboard edits a draft and nothing is enforced until it is published.

| Endpoint | Role | Body / query | Answer |
|---|---|---|---|
| `GET config` | viewer | | `{live, draft, changes[{id, text, at}], attack{enabled, until}}`. `changes` is the difference between live and draft, as sentences; the server writes them, so the review dialog and the audit log agree. |
| `PUT config` | developer | `{config}` | Replaces the draft; answers like `GET config`. Validates rules, addresses and plan limits (below): 400 for a bad rule or address, 409 over a limit. |
| `POST publish` | admin | | Draft becomes live; each change goes in the firewall audit log, plus one "published N changes" entry; also an org audit entry `firewall.publish`. 409 if there is nothing to publish. |
| `POST discard` | developer | | Draft is reset to live. |
| `PUT attack-mode` | admin | `{enabled, hours}` (`hours` 1, 6, 24, or 0 = until turned off) | **Not staged**: applies at once. Every visitor is challenged until it ends. |
| `GET traffic` | viewer | `from, to, group=ip\|ua\|path\|host\|as_name\|country\|rule, action=denied,…` | `{series[{t, allowed, denied, challenged, logged, rate_limited}], totals, groups[{key, count, series[12]}]}`. |
| `GET bots` | viewer | `from, to` | `{total, bot_requests, series, verified[], unknown[]}` (each bot: name, category, count, series[12]). |
| `GET audit` | viewer | `from, to, kind?` | `{items[{id, at, actor, kind, text}]}`; kinds `rule, ip_block, bypass, bots, attack_mode, publish`. |
| `GET persistent-actions`, `DELETE persistent-actions/{id}` | viewer, developer | `from, to, type?, action?, q?` | Clients kept denied or challenged after a rate limit or rule: `{id, type, action, host, ip, start, end, requests}`. |

- **Configuration** (`FwConfig`, `web/src/lib/firewall.ts`): `rules[]` (`{id, name, description, conditions, action{action,
  params}, enabled}`, evaluated top to bottom), `ip_blocks[]` and `bypasses[]` (`{id, ip, host, note}`; `ip` is IPv4 or CIDR
  from /8, `host` is `*`, a hostname or `*.domain`), `bots{protection: off|log|challenge, ai: allow|log|deny}`,
  `known_bad_bots: off|log|deny`.
- **Conditions** are ORed groups of ANDed `{attr, op, value, key?}` over `path, raw_path, method, ua, header, query, cookie,
  host, env, ip, protocol, scheme, country, bot_name, bot_category`, with the operators of 6.4.
- **Actions** and their `params`: `log`, `deny`, `challenge`, `bypass`; `ratelimit` (`requests`, `window` seconds 1 to 86400,
  `key` ip|ip_path|header, `then` deny|log, optional `persist` minutes: creates a persistent action); `redirect`
  (`location` starting with http://, https:// or /, `status` 301|302|307|308).
- **Order the routers apply things in:** system mitigations and bypasses, Attack Mode, IP blocks, custom rules (first
  terminal action wins; `log` does not end it), bot management, managed rulesets. The dashboard's Execution Order sheet shows
  this, so it has to be true.
- **Plan limits** (6.2 `limits.firewall`): custom rules (every rule except rate limits), `rate_limits`, `ip_blocks`,
  `bypasses` (0 on Hobby: the control shows "Upgrade to Pro"). The `PUT` is refused over them.
- **Each request needs a recorded decision** (action and the rule that made it) for traffic, rule hit counts and bot views;
  the mock decides after the fact with `decide()` in `web/src/api/mock/firewall.ts`, which is a readable spec of the order above.
- **Not built:** alerts (the Overview card is disabled), the OWASP ruleset (shown as "Coming soon"), AI rule generation
  (disabled), drag-to-reorder (rules have up/down buttons instead), IPv6 addresses, the Traffic page's "Add filter".

### 6.7 CDN (phase 16): `/api/v1/orgs/{org}/service-envs/{id}/cdn/...`

Redirects and routing rules take effect at once. Nothing is staged and nothing needs a deployment; each change is logged.

| Endpoint | Role | Body / query | Answer |
|---|---|---|---|
| `GET summary` | viewer | `from, to` (epoch seconds) | `{routers[{name, requests, share}], hosts[…same], requests{total, error_rate, ttfb_p90, series[12], errors[12], ttfb[12]}, caching{hit_rate, hits, misses, bypasses, *_series[12]}, static{requests, bytes, series[12], top[{path, requests, bytes}]}}`. All from the router request log (6.1). `hit_rate` is hits over all requests; "static" is requests whose path ends in a file extension. |
| `POST purge` | developer | `{kind: tag\|path\|all, tags?[], paths?[], layer?: edge\|origin}` | 201 `{id, at, actor, kind, targets[], layer}`. 400 for an empty list, a path not starting with `/`, more than 16 entries, or `all` without a `layer`. Tags and paths always clear the edge cache. Also an org audit entry `cdn.purge`. |
| `GET purges` | viewer | | `{items[]}`, newest first. |
| `GET redirects` | viewer | | `{items[{id, source, destination, status, case_sensitive}], limit}` (`limit` from `platform-limits`; 0 on Hobby). |
| `POST redirects` | developer | `{source, destination, status, case_sensitive}` | 201. 400 bad input (`source` starts with `/`; `destination` starts with `/`, `http://` or `https://`; `status` 301, 302, 307, 308; not the same as the source). 409 over the limit (Hobby: "Redirects are part of Pro.") or a source that already has one (compared case-insensitively unless `case_sensitive`). |
| `PUT redirects/{rid}`, `DELETE redirects/{rid}` | developer | same body | 200 / 204; 404 unknown. |
| `POST redirects/import` | developer | `{items[]}` | 201 `{added, skipped}`. All or nothing: one bad item is a 400 naming its number. Sources that already exist are skipped. |
| `GET routes` | viewer | | `{items[], limit}` in evaluation order. |
| `POST routes`, `PUT routes/{rid}`, `DELETE routes/{rid}` | developer | `{name, description, enabled, case_sensitive, conditions, actions[{action, params}]}` | 201 / 200 / 204. 400 for a bad rule (same check as the dashboard: `routeError` in `web/src/lib/cdn.ts`), 409 over the limit. Each writes a history entry ("You created / updated / enabled / disabled / deleted rule “X”"). |
| `PUT routes/order` | developer | `{ids[]}` | Every rule exactly once, or 400. The order is the evaluation order. |
| `GET routes/history` | viewer | | `{items[{id, at, actor, text}]}`. |

- **Conditions** are the `lib/conditions` groups (ORed groups of ANDed tests) over `path, host, method, header, query, cookie`.
  A `path` test may use `:name` and `*`; `case_sensitive` applies to path tests.
- **Actions**, applied in order: `rewrite {to}`, `redirect {to, status}`, `status {code 100–599}`, `response_header {name,
  value}`, `request_header {name, value}`, `request_query {name, value}`.
- **Order a router applies things in:** firewall, redirects (first match), routing rules (top to bottom; a rewrite or redirect
  ends the chain), cache, service. The dashboard's Routing Order sheet shows this, so it has to be true.
- **Router work this needs:** redirects and rules pushed to every router without a deploy (a version number on the
  configuration is enough), cache tagging (`Cache-Tag` response header from the service) and purge by tag or path prefix, a
  per-request record of which cache layer answered.
- **Not built:** the dotted world map, rule hit counts, "Case Sensitive" per condition (it is per rule), version history with
  restore, cache purge by environment (a service environment is already one environment).

### 6.8 Web Analytics and Speed Insights (phase 17): `/api/v1/orgs/{org}/service-envs/{id}/...`

Both are per service environment, off until an admin turns them on, and need a plan that includes them
(`platform-limits`: `analytics`, `speed_insights`).

| Endpoint | Role | Body / query | Answer |
|---|---|---|---|
| `GET analytics/config`, `GET insights/config` | viewer | | `{enabled, since}` (`since`: when it was last turned on; nothing is counted before it). |
| `PUT analytics/config`, `PUT insights/config` | admin | `{enabled: bool}` | The config. 409 "… is part of Pro." when turning on without the plan; turning off is always allowed. Written to the org audit log (`analytics.enable`, `insights.disable`, …). |
| `GET analytics` | viewer | `from, to` (epoch seconds), `filter=dim:value,dim:value` (values URI-encoded) | 409 while off. `{from, to, totals{visitors, page_views, bounce_rate}, previous{…same, for the period just before, for the change pills}, series[{t, …totals}], rows{page, route, hostname, referrer, country, device, browser, os: [{key, visitors}]}}`; rows are the top 10 by visitors. Filters are ANDed. |
| `GET insights` | viewer | `from, to, device=desktop\|mobile, metric=res\|fcp\|lcp\|inp\|cls\|ttfb, pct=75\|90\|95\|99, nav=all\|hard\|soft` | 409 while off. `{samples, metrics[{id, value, score, dist{good, ni, poor}}], series[{t, value\|null}], routes[], paths[], countries[] : {key, value, score, samples}}`. `value` is at the chosen percentile; `series`, `routes`, `paths` and `countries` are for the chosen `metric`. |

- **Analytics needs no script.** The routers already log every request, so a visitor is a client address plus its User-Agent,
  a page view is a successful GET for something that is not a file, and bots and `curl` are left out. A session (for the
  bounce rate) is one visitor on one day; a bounce is a session with one page view. The mock cannot tell (its stream is
  thinned), so it counts a seeded 45% of sessions as bounces. Device, browser and OS come from the User-Agent. Referrers are
  the host of the `Referer` header, or "Direct". UTM parameters, events and flags are not built.
- **Speed Insights needs a beacon.** A page loads `/_transform/insights.js` (the edge serves it; there is nothing to
  install), which reports `{route, path, nav: hard|soft, device, fcp, lcp, inp, cls, ttfb}` once per page view to an
  endpoint the router exposes. The control plane stores the reports (or digests per route/device/country/hour) and answers
  percentiles. The mock makes one report per page view up from a per-route base speed.
- **Scoring** (`web/src/lib/insights.ts`, mirrored by the mock): each timing has a good and a poor limit (LCP 2.5s / 4s, FCP
  1.8s / 3s, INP 200ms / 500ms, CLS 0.1 / 0.25, TTFB 0.8s / 1.8s). Score is 90 to 100 up to good, 50 to 90 up to poor, then
  under 50. RES is the weighted score of the five 75th-percentile values (LCP 30%, INP 30%, FCP 15%, CLS 15%, TTFB 10%).
  The dashboard's three columns (Poor under 50, Needs Improvement 50 to 90, Great over 90) use the same bands, so the
  server must send `score` computed this way.
- **Not built:** analytics custom events, UTM and flags, a world map in Speed Insights, per-environment selection (a service
  environment is one environment), a data-retention setting.

### 6.9 Storage: Blob stores (phase 18): `/api/v1/orgs/{org}/...`

A store belongs to the organization and is connected to any number of projects. Connecting is the only thing that makes a store
visible to code: it writes environment variables into the project's services.

| Endpoint | Role | Body / query | Answer |
|---|---|---|---|
| `GET blob-regions` | viewer | | `{items[{id, label}]}`: the regions the control plane's blob backends offer. |
| `GET stores` | viewer | `project?` | `{items[Store], limit}`; with `project` only stores connected to it. `limit` is the plan's `blob_stores`. |
| `POST stores` | developer | `{name, region, access: private\|public, connect?{project_id, prefix, token}}` | 201 Store. 400 bad name (up to 32 of `A-Za-z0-9_-`), region or access; 409 name taken (compared case-insensitively) or over the plan's store limit. With `connect` the store is connected in the same call, and nothing is created if the connection fails. |
| `GET stores/{sid}`, `PATCH stores/{sid}` | viewer / admin | `{name}` | Store. |
| `DELETE stores/{sid}` | admin | `{confirm: [name, "delete my blob"]}` | 204; 400 unless both phrases match. Removes the variables from every connected project. |
| `POST stores/{sid}/rotate` | admin | `{delay_days: 0..30}` | `{rotated_at, old_token_valid_until}`: new tokens for every connection; the old one works until then. |
| `POST stores/{sid}/connections` | developer | `{project_id, prefix, token}` | 201 Connection. |
| `PATCH stores/{sid}/connections/{cid}`, `DELETE …` | developer | `{prefix}` | Renames the variables / removes them. |
| `GET stores/{sid}/blobs` | viewer | `prefix?, q?` | `{prefix, folders[], items[{pathname, size, content_type, uploaded_at, url}]}`: one level at a time (folders end in `/`). `q` matches a name or URL. |
| `PUT stores/{sid}/blobs` | developer | `{pathname, size, content_type}` | 201 the object; replaces one at the same path. The mock takes the metadata only; the real route takes the bytes (a streaming `PUT`, as the SDK sends them). 409 when the plan's storage is full. |
| `DELETE stores/{sid}/blobs?pathname=` | developer | | 204; a path ending in `/` deletes the folder and what is in it. |
| `POST stores/{sid}/folders` | developer | `{path}` | 201; stored as a zero-byte object named `path/`. |
| `GET stores/{sid}/credentials` | viewer | | `{access_keys[], tokens[]}`. Never a secret: each entry has a `hint` (the last 4 characters). |
| `POST stores/{sid}/access-keys` | admin | `{name}` | 201 `{key, secret_access_key}`: the 40-character secret is returned once. At most 5 active keys (409). |
| `DELETE stores/{sid}/access-keys/{kid}` | admin | | 204; the key stays listed as `revoked`; 409 if it already was. |
| `POST stores/{sid}/tokens` | developer | `{kind: read_write\|read_only, name?, expires_in_days?}` | 201 `{token, value}`: `trf_blob_rw_…` or `trf_blob_ro_…`, returned once. |
| `DELETE stores/{sid}/tokens/{tid}` | developer | | 204; listed as `revoked` afterwards. |
| `POST stores/{sid}/env-local` | developer | `{prefix, token_kind, s3?}` | 201 `{vars[{key, value, secret}], content}`: issues a token named `.env.local` (and, with `s3`, an access key: admin only) and returns the lines once. |
| `GET blob-usage` | viewer | `from, to, project?` | `{series[24]{t, simple, advanced, transfer_in, transfer_out}, stores[{id, name, size, simple, advanced, transfer_in, transfer_out, series[12]}]}` for Observability → Blob. |

- **Store:** `{id, name, region, access, created_at, token_rotated_at, size, objects, simple_ops, advanced_ops, transfer_bytes,
  limits{storage_bytes, simple_ops, advanced_ops, transfer_bytes}, connections[{id, project_id, project_name, prefix,
  environments[], vars[]}]}`. The operation and transfer counters are this month's. Simple operations are list and head;
  advanced are put, copy and delete.
- **A connection writes** `<PREFIX>_STORE_ID` (readable) and, unless `token` is false, `<PREFIX>_READ_WRITE_TOKEN` (secret) into the
  env of **every service environment of the project**, in one change (the env version goes up once). The prefix is capitals,
  digits and `_`, starting with a letter. It is refused (409) when any of the names is already set on any of those services, so
  nothing is overwritten; a store is connected to a project once.
- **Plan** (`platform-limits`): `blob_stores` (Hobby 1, Pro 5, Scale 25); the per-store limits are the `limits` object above.
- **Services of the control plane this needs:** blob storage backends and their regions in its config, per-store tokens that can be
  rotated with an overlap, request counters per store, and (for private stores) token checks at the blob routers.
- **Not built:** other store types (Global Config and marketplace databases are listed as "Coming soon"), the type filter, upload of folders, a
  store firewall, transferring a store to another team, revoking a single token.

### 6.10 Sandboxes (phase 19): `/api/v1/orgs/{org}/...`

A sandbox is a short-lived micro-VM that belongs to the organization (not to a project). It stops by itself when its timeout
passes. The control plane's `internal/microvm` (Firecracker) already runs builds; sandboxes are a new resource on top of it.

| Endpoint | Role | Body / query | Answer |
|---|---|---|---|
| `GET sandboxes` | viewer | | `{items[Sandbox], limit, running}`: `limit` is the plan's `sandboxes` (running at once). |
| `POST sandboxes` | developer | `{name?, runtime?, vcpu?, memory_gb?, timeout_min?, repo_url?, ref?, ports?[], snapshot_id?}` | 201 Sandbox. Defaults: Node.js 22, 2 vCPU, 4 GB, 30 minutes (or the snapshot's own size and runtime). A name is made up when left out. 400 bad name (up to 32 of `A-Za-z0-9_-`), runtime, size, timeout, https repository or ports (up to 4, 1 to 65535, each once); memory must be at least 1 GB per vCPU; 404 snapshot; 409 a running sandbox already has the name, or the plan's running limit is reached. |
| `GET sandboxes/{id}` | viewer | | Sandbox. A running one past its timeout is answered as stopped (`stopped_reason: "timeout"`). |
| `POST sandboxes/{id}/stop` | developer | | Sandbox, `stopped_reason: "requested"`. 409 when it is not running. |
| `DELETE sandboxes/{id}` | developer | | 204, running or not. Its snapshots stay. |
| `POST sandboxes/{id}/snapshots` | developer | `{name?}` | 201 Snapshot of the filesystem. |
| `GET snapshots`, `DELETE snapshots/{id}` | viewer / developer | | `{items[{id, name, sandbox_id, sandbox_name, size_bytes, created_at}]}` / 204. |
| `GET sandboxes/{id}/logs` | viewer | | `{items[{t, stream: stdout\|stderr, text}]}`: creation, clone, ports, ready, and why it stopped. A real one also carries what the shell ran. |
| `POST sandboxes/{id}/shell-tickets` | developer | | The same ticket as a service's (`ShellTicket`, valid 30 seconds); `path` is `…/sandboxes/{id}/shell`, a WebSocket speaking `transform.shell.v1`. 409 when stopped. |
| `GET sandbox-usage` | viewer | `from, to` | `{series[24]{t, created, running}, sandboxes[{id, name, status, cpu_seconds, memory_gb, transfer_in, transfer_out}]}` for Observability → Sandboxes. |

- **Sandbox:** `{id, name, runtime, vcpu, memory_gb, timeout_min, status: running|stopped, stopped_reason: requested|timeout|null,
  created_at, created_by, expires_at, stopped_at, repo_url, ref, snapshot_id, ports[{port, url}]}`. Runtimes: `node22`,
  `python312`, `ubuntu`. vCPUs 1/2/4/8; memory 1/2/4/8/16 GB; timeouts 5, 15, 30, 60, 180, 300 minutes.
- **Plan** (`platform-limits`): `sandboxes` is the number running at once (Hobby 1, Pro 10, Scale 50).
- **Control-plane work:** VM images per runtime, a clone step (repository and ref into `/workspace`), a public address per
  exposed port through the edge routers, a timer that stops expired sandboxes, filesystem snapshots, the shell bridge from the
  existing instance shell, and CPU, memory and transfer counters per sandbox.
- **Not built:** Drives for sandboxes, the CLI (`transform sandbox …`; the page shows its commands), per-sandbox environment
  variables, extending a timeout, and a "Copy Prompt for Agent" button.

### 6.11 Drives and Daemons (phase 20): `/api/v1/orgs/{org}/...`

Neither has a resource of its own. Both are views over what the control plane already knows about services.

| Endpoint | Role | Query | Answer |
|---|---|---|---|
| `GET disks` | viewer | | `{items[DriveRow], provisioned_bytes, used_bytes, limit_gb}`: the disk of every service env in the organization that ever had one. `DriveRow` is the existing `DiskState` plus `service_env_id, project_id, project_name, service_name, environment_name`. Deleted disks are listed but not counted in the totals. `limit_gb` is the plan's `disk_max_gb` for one disk. |
| `GET projects/{project}/daemons` | viewer | `environment?` | `{items[Daemon]}`: the project's active container services (static sites are left out). 404 for an unknown project. |

- **Daemon:** `{service_env_id, service_name, environment_name, state: running|degraded|stopped|building, instances_running,
  instances_desired, instance_type, running_since, last_deploy_at, last_deploy_sha, restarts}`. `state` is `stopped` when no
  instance is wanted, `building` while a deployment is pending or in progress, `degraded` when fewer instances run than are
  wanted, else `running`. `running_since` is when the oldest running instance started; `restarts` is the sum over instances
  since they started. Both come from the data behind `GET …/instances`.
- **A disk page row** links to the service's own Disk page, so nothing new is needed to change a disk.
- **Not built:** a time range on Daemons (restarts are lifetime counts), and Daemons that are not services (cron-like jobs).

### 6.12 Control-plane work, by area

What each area asked of the edge routers and the control plane, in one place (all of it built: `control-plane/PLAN.md`,
Phases 24 to 43). Each endpoint list is in the section named.

| Area | Work | Section |
|---|---|---|
| Observability, Analytics, Speed Insights, CDN overview | A request log from the edge routers, one row per request: time, host, path, route, method, status, duration, bytes in and out, cache result (HIT, MISS, BYPASS), client IP, country, ASN, user agent, bot name and category, referrer, router. Aggregations by service, route, path and status, kept as long as the plan says. | 6.1, 6.4, 6.7, 6.8 |
| Observability notebooks and alerts | Saved queries, alert rules evaluated every minute, and an `alert.fired` event that the notification bell shows. | 6.4 |
| Traces | An OTLP/HTTP ingest per service (token per service env), span storage and search, and a way to read a whole trace. | 6.5 |
| Firewall | Rule evaluation in the edge routers in the order the dashboard shows (system, attack mode, IP blocks, custom rules, bots, rulesets), staged versions of the configuration with publish and discard, rate-limit counters, persistent actions, and an audit log. | 6.6 |
| CDN | A cache with purge by tag, path prefix or everything, redirects and routing rules evaluated after the firewall, and a history of both. | 6.7 |
| Speed Insights | A vitals beacon script served by the edge, and p75 to p99 storage per route, device and country. | 6.8 |
| Storage | Blob backends and regions, tokens that can be rotated with an overlap, request counters, and variables written into a project's services. | 6.9 |
| Sandboxes | Micro-VM images, a clone step, public addresses per port, expiry, snapshots and a shell bridge on top of `internal/microvm`. | 6.10 |
| Drives, Daemons | Nothing new: two read-only views. | 6.11 |
| Sleep and wake | The edge holds requests for a sleeping service and signals a wake; the host agent keeps a paused or checkpointed container and resumes it; wake latency is recorded (`wake_ms`) and exposed as a metric. Plan limits `always_on` and `sleep_after_max_min`. | `service-envs/{id}/wake`, settings keys `run.sleep.*` |
| Account, billing, team settings | Personal access tokens (hashed, shown once, scoped to an account or a team), invites, linked logins through transform-identity; a billing provider behind `billing/checkout` and `billing/portal` (hosted pages, so no card data touches the dashboard) with invoices and a spend limit that can pause projects; signed webhooks with a delivery log; deployment protection enforced at the edge; delete and leave team. | `me/*`, `orgs/{org}/billing`, `spend`, `invoices`, `webhooks`, `protection` |
| Blob credentials | An S3-compatible front for each store (path-style, access key pair, secret shown once), read-write and read-only tokens with optional expiry, rotation that reissues every connection's token. | 6.9 |
| Sandbox environment | `PUT sandboxes/{id}/env` (secret values write-only and never returned), `POST sandboxes/{id}/extend` up to the plan's `sandbox_max_min`, applied to new shells. | 6.10 |
| Firewall traffic filter, Daemons range, UTM | `filter=dim:value,...` on `firewall/traffic`; `from` and `to` on `daemons` (restarts counted inside the range); `utm_*` dimensions on web analytics rows, so the edge request log must keep the five UTM query parameters. | 6.6, 6.8, 6.11 |

### 6.13 Not planned yet, listed so nobody is surprised

Anything in the planning notes marked "Not built" in the sections above, and Flags, AI Gateway and the AI rule and query
assistants (their boxes are drawn disabled with "Not available yet").


