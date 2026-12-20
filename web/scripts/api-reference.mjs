// Writes control-plane/api/API_REFERENCE.md from control-plane/api/openapi.yaml.  Run: npm run docs:api
import { readFileSync, writeFileSync } from "node:fs";
import { load } from "js-yaml";

const specPath = new URL("../../control-plane/api/openapi.yaml", import.meta.url);
const outPath = new URL("../../control-plane/api/API_REFERENCE.md", import.meta.url);
const spec = load(readFileSync(specPath, "utf8"));
const METHODS = ["get", "post", "put", "patch", "delete"];
const ops = Object.entries(spec.paths).flatMap(([path, item]) => METHODS.filter((m) => item[m]).map((m) => ({ method: m.toUpperCase(), path, item, op: item[m] })));

const USED_BY = {
  orgs: "Projects, Usage, Members, Activity, Audit log, Settings",
  projects: "Project pages, Settings → Environments and Hooks, Create New",
  deployments: "Deployments, Environment Variables, Logs, Settings",
  builds: "Deployment detail (build log)",
  domains: "Domains",
  events: "Activity, the notification bell",
  members: "Members",
  github: "Import a repository",
  account: "Sign in, the account menu",
  hosts: "Operator console (not the dashboard)",
  platform: "Every page with a time range or a plan gate",
  observability: "Observability: Overview, Query, Notebooks, Alerts, Services, Edge Requests",
  traces: "Traces",
  firewall: "Firewall: Overview, Rules, Audit Log, Bot Management, Traffic, Persistent Actions",
  cdn: "CDN: Overview, Caches, Redirects, Routing Rules",
  analytics: "Analytics",
  insights: "Speed Insights",
  storage: "Storage and the Blob store pages, Observability → Blob",
  sandboxes: "Sandboxes, Snapshots, Observability → Sandboxes",
  drives: "Drives",
  daemons: "Daemons",
};
const TAG_ORDER = ["account", "orgs", "members", "github", "projects", "deployments", "builds", "domains", "events", "platform", "observability", "traces", "firewall", "cdn", "analytics", "insights", "storage", "sandboxes", "drives", "daemons", "hosts"];

const refName = (r) => r.split("/").pop();
const resolve = (s) => (s?.$ref ? spec.components.schemas[refName(s.$ref)] : s);
function typeOf(s) {
  if (!s) return "";
  if (s.$ref) return `[${refName(s.$ref)}](#schema-${refName(s.$ref).toLowerCase()})`;
  if (s.oneOf) return s.oneOf.map(typeOf).join(" or ");
  if (s.allOf) return s.allOf.map(typeOf).join(" + ");
  if (s.enum) return s.enum.map((v) => `\`${v}\``).join(" \\| ");
  if (s.type === "array") return `${typeOf(s.items)}[]`;
  if (s.type === "object" && s.additionalProperties && !s.properties) return `map of ${typeOf(s.additionalProperties)}`;
  if (s.type === "object") return "object";
  return (s.type ?? "") + (s.format ? ` (${s.format})` : "") + (s.nullable ? ", nullable" : "");
}
const esc = (t) => String(t ?? "").replace(/\|/g, "\\|").replace(/\n+/g, " ");
function fields(s, indent = "") {
  const flat = s.allOf ? s.allOf.flatMap((p) => (resolve(p)?.properties ? [resolve(p)] : [])) : [s];
  const rows = [];
  for (const part of flat) {
    const req = new Set(part.required ?? []);
    for (const [k, v] of Object.entries(part.properties ?? {})) rows.push(`| ${indent}\`${k}\` | ${typeOf(v)} | ${req.has(k) ? "yes" : ""} | ${esc(v.description)} |`);
  }
  return rows;
}
function table(s, inline = false) {
  if (!inline && s?.$ref) return `Schema: ${typeOf(s)}\n`;
  const base = resolve(s);
  if (!base) return "";
  if (base.type === "array" || (!base.properties && !base.allOf)) return `Type: ${typeOf(s)}\n`;
  const rows = fields(base);
  return rows.length ? `| Field | Type | Required | Notes |\n|---|---|---|---|\n${rows.join("\n")}\n` : "";
}
const bodyOf = (op) => op.requestBody?.content?.["application/json"]?.schema;
function answerOf(op) {
  for (const [code, r] of Object.entries(op.responses)) if (code !== "default" && /^2/.test(code)) return { code, schema: r.content?.["application/json"]?.schema, desc: r.description };
  return {};
}
function curl(o) {
  const path = o.path.replace("{org}", "acme").replace(/\{([a-z_]+)\}/g, (_, n) => `<${n}>`);
  const q = (o.op.parameters ?? []).map((p) => (p.$ref ? spec.components.parameters[refName(p.$ref)] : p)).filter((p) => p.in === "query" && p.required).map((p) => `${p.name}=<${p.name}>`);
  const body = bodyOf(o.op) ? ` \\\n  -H 'Content-Type: application/json' \\\n  -d '${JSON.stringify(example(bodyOf(o.op)))}'` : "";
  return `curl -X ${o.method} 'https://transform.example${path}${q.length ? "?" + q.join("&") : ""}' \\\n  -H "Authorization: Bearer $TRANSFORM_TOKEN"${body}`;
}
function example(s, depth = 0) {
  s = resolve(s) ?? {};
  if (s.allOf) return Object.assign({}, ...s.allOf.map((p) => example(p, depth)));
  if (s.example !== undefined) return s.example;
  if (s.enum) return s.enum[0];
  if (s.type === "array") return depth > 2 ? [] : [example(s.items, depth + 1)];
  if (s.type === "object" || s.properties) {
    if (depth > 2) return {};
    const out = {};
    const req = s.required ?? Object.keys(s.properties ?? {});
    for (const k of req) if (s.properties?.[k]) out[k] = example(s.properties[k], depth + 1);
    return out;
  }
  if (s.type === "integer" || s.type === "number") return 0;
  if (s.type === "boolean") return false;
  return "string";
}

const lines = [];
const w = (...a) => lines.push(...a);
w("# Transform control plane: API reference", "",
  "> Generated from [`openapi.yaml`](openapi.yaml) by `npm run docs:api` in `web/`. Do not edit by hand; change the spec and regenerate.", "",
  "`openapi.yaml` is the source of truth for every request the dashboard makes. An operation marked **planned** is called by the dashboard and answered by its mock backend (`web/src/api/mock/`), but the Go server does not serve it yet. Build it to this contract, then remove its `planned` tag so code generation includes it. `web/tests/contract/openapi.test.ts` fails if the mock and the spec drift apart.", "",
  "## Conventions", "",
  "- **Base path** `/api/v1`. **Auth** `Authorization: Bearer <token>`, `X-API-Key`, or the `cp_session` cookie (unsafe methods by cookie also send `X-CSRF-Token` from `GET /api/v1/me`).",
  "- **Errors** are RFC 9457 `application/problem+json` (`type, title, status, detail, code, request_id`). An organization you are not in is **404**, never 403.",
  "- **Roles** low to high: `viewer`, `developer`, `admin`, `owner`. Each operation lists the lowest that may call it. Too low is **403**.",
  "- **Plan gates** are listed as *plan limit*. A feature the plan lacks is **402** with `code: plan_required`, `feature` and `required_plan`; a count at its limit is **409** (see the operation).",
  "- **Time** in query strings and series is Unix **seconds** (`from`, `to`, `t`); `*_at` fields are RFC 3339 strings. Span `start` is milliseconds.",
  "- **Lists** answer `{ \"items\": [...] }`, with `next_cursor` where paged.",
  "- **Request bodies** are JSON. Unknown fields are ignored; a missing or invalid one is **400** with `errors[{field, message}]`.", "");

const tags = [...new Set(ops.flatMap((o) => o.op.tags.filter((t) => t !== "planned")))].sort((a, b) => (TAG_ORDER.indexOf(a) + 1 || 99) - (TAG_ORDER.indexOf(b) + 1 || 99));
w("## Contents", "", ...tags.map((t) => `- [${t}](#${t}) (${ops.filter((o) => o.op.tags.includes(t)).length})`), "- [Control-plane work by area](#control-plane-work-by-area)", "- [Schemas](#schemas)", "");
for (const t of tags) {
  const tagInfo = spec.tags.find((x) => x.name === t);
  w(`## ${t}`, "", ...(tagInfo?.description ? [`${tagInfo.description}.`, ""] : []), ...(USED_BY[t] ? [`**Used by:** ${USED_BY[t]}.`, ""] : []));
  for (const o of ops.filter((x) => x.op.tags.includes(t))) {
    const planned = o.op["x-status"] === "planned";
    w(`### \`${o.method} ${o.path}\``, "", `**${o.op.summary}** · operationId \`${o.op.operationId}\` · ${planned ? "**planned**" : "live"}${o.op["x-plan-limit"] ? ` · plan limit \`${o.op["x-plan-limit"]}\`` : ""}`, "");
    if (o.op.description) w(o.op.description.trim().replace(/\n+/g, " "), "");
    const params = [...(o.item.parameters ?? []), ...(o.op.parameters ?? [])].map((p) => (p.$ref ? spec.components.parameters[refName(p.$ref)] : p)).filter((p) => p.in === "query");
    if (params.length) w("**Query**", "", "| Name | Type | Required | Notes |", "|---|---|---|---|", ...params.map((p) => `| \`${p.name}\` | ${typeOf(p.schema)} | ${p.required ? "yes" : ""} | ${esc(p.description)} |`), "");
    const b = bodyOf(o.op);
    if (b) w("**Body**", "", table(b));
    const a = answerOf(o.op);
    w(`**Answer** \`${a.code ?? "?"}\`${a.schema ? "" : ` ${a.desc ?? ""}`}`, "");
    if (a.schema) w(table(a.schema));
    w("```bash", curl(o), "```", "");
  }
}
w("## Control-plane work by area", "",
  "What each area asks of the edge routers and the control plane, beyond serving the endpoints above.", "",
  "| Area | Work |", "|---|---|",
  "| Observability, Analytics, Speed Insights, CDN overview | A request log from the edge routers, one row per request: time, host, path, route, method, status, duration, bytes in and out, cache result (HIT, MISS, BYPASS), client IP (hashed or truncated unless the firewall needs it), country, ASN, user agent, bot name and category, referrer, router. Aggregated per minute and by dimension, kept as long as the plan says. |",
  "| Observability notebooks and alerts | Saved queries; alert rules evaluated every minute; an `alert.fired` event (add it to `EventKind` and the notification kinds). |",
  "| Traces | An OTLP/HTTP ingest per service environment (a token per environment), span storage and search, reading a whole trace. |",
  "| Firewall | Rule evaluation in the routers in this order: system rules, Attack Mode, IP blocks, custom rules, bots, managed rulesets. Staged versions of the configuration with publish and discard, rate-limit counters, persistent actions, an audit log. |",
  "| CDN | A cache with purge by tag, path prefix or everything; redirects and routing rules evaluated after the firewall; history of both. |",
  "| Speed Insights | A vitals beacon script served by the edge; p75 to p99 storage per route, device and country. |",
  "| Storage | Blob backends and regions, tokens that can be rotated with an overlap, S3-compatible access keys, request counters, and variables written into a project's services. |",
  "| Sandboxes | Micro-VM images, a clone step, public addresses per exposed port, expiry, snapshots and a shell bridge on top of `internal/microvm`. |",
  "| Drives, Daemons | Nothing new: read-only views over services. |", "");
w("## Schemas", "");
for (const [name, s] of Object.entries(spec.components.schemas)) {
  w(`<a id="schema-${name.toLowerCase()}"></a>`, `### ${name}`, "", ...(s.description ? [esc(s.description), ""] : []), table(s, true) || `Type: ${typeOf(s)}\n`);
}
writeFileSync(outPath, lines.join("\n") + "\n");
console.log(`wrote ${outPath.pathname} (${lines.length} lines, ${ops.length} operations)`);
