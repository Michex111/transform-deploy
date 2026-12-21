/**
 * Observability for the whole org: request summaries across services, the query engine behind the Query page, saved
 * queries (notebooks) and alert rules. Everything is computed from the fake edge traffic in ./edge.ts.
 */
import type { ApiEvent, ServiceEnv } from "../types";
import { matchGroups } from "@/lib/conditions";
import { metricOf, type AlertRule, type Notebook, type QueryResult, type QuerySpec } from "@/lib/observability";
import { db } from "./data";
import { dimValue, edgeSamples, summarize, summaryArgs, type EdgeGroup } from "./edge";
import { needs } from "./org";
import { limitsNow } from "./platform";
import { json, problem, route, empty } from "./router";

const O = "/api/v1/orgs/{org}/observability";
const allEnvs = (): (ServiceEnv & { project_id: string })[] => Object.entries(db.serviceEnvs).flatMap(([pid, es]) => es.filter((e) => !e.deleted).map((e) => ({ ...e, project_id: pid })));
const MIN = 60_000;

/** The environments a request narrows to: one service environment, the ones named `env`, or all. */
function scoped(q: { service_env?: string | null; env?: string | null }) {
  return allEnvs().filter((e) => (!q.service_env || e.id === q.service_env) && (!q.env || e.environment_name === q.env));
}

// -- summary: the series and the biggest values of one dimension, across the services in scope ------------------------
route("GET", `${O}/summary`, ({ q }) => {
  const now = Date.now();
  const a = summaryArgs(q, now);
  if (a instanceof Response) return a;
  const envs = scoped({ service_env: q.get("service_env"), env: q.get("env") });
  const out = summarize(envs.flatMap((e) => edgeSamples(e.id, a.from, a.to, now)), a.from, a.to, a.group, a.limit);
  if (a.group === "service") {
    // A service with no traffic still has a row.
    for (const e of envs) {
      const key = `${e.service_name} · ${e.environment_name}`;
      if (!out.groups.some((g) => g.key === key)) out.groups.push({ key, ref: e.id, requests: 0, errors: 0, cached: 0, miss: 0, bypass: 0, bytes_out: 0, bytes_in: 0, p75_ms: 0, series: new Array(12).fill(0) as number[] });
    }
    for (const g of out.groups) (g as { project_id?: string }).project_id = envs.find((e) => e.id === g.ref)?.project_id;
  }
  return json({ ...out, environments: [...new Set(allEnvs().map((e) => e.environment_name))].sort() });
});

// -- query ----------------------------------------------------------------------------------------------------------
const rank = (xs: number[], f: number) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.min(xs.length - 1, Math.max(0, Math.ceil(xs.length * f) - 1))]! : 0);
function reduce(agg: string, xs: number[]): number {
  if (!xs.length) return 0;
  switch (agg) {
    case "sum": return xs.reduce((a, b) => a + b, 0);
    case "avg": return xs.reduce((a, b) => a + b, 0) / xs.length;
    case "min": return Math.min(...xs);
    case "max": return Math.max(...xs);
    case "p75": return rank(xs, 0.75);
    case "p95": return rank(xs, 0.95);
    case "p99": return rank(xs, 0.99);
    default: return 0;
  }
}

export function runQuery(spec: QuerySpec, from: number, to: number, now = Date.now()): QueryResult {
  const metric = metricOf(spec.metric);
  const samples = scoped(spec).flatMap((e) => edgeSamples(e.id, from, to, now)).filter((s) => matchGroups(spec.filter, (attr) => dimValue(s, attr as EdgeGroup)));
  const step = Math.max(MIN, Math.ceil((to - from) / 48 / MIN) * MIN);
  const n = Math.ceil((to - from) / step);
  const ts = Array.from({ length: n }, (_, i) => Math.floor((from + i * step) / 1000));
  const value = (s: (typeof samples)[number]): number => {
    switch (spec.metric) {
      case "requests": return s.w;
      case "errors": return s.status >= 500 ? s.w : 0;
      case "latency": return s.ms;
      case "bytes_out": return s.bytes_out * s.w;
      case "bytes_in": return s.bytes_in * s.w;
      case "cache_hits": return s.cache === "HIT" ? s.w : 0;
      default: return 0;
    }
  };
  const groups = new Map<string, { key: Record<string, string>; all: number[]; buckets: number[][] }>();
  for (const s of samples) {
    const key = Object.fromEntries(spec.by.map((d) => [d, dimValue(s, d as EdgeGroup)]));
    const id = JSON.stringify(key);
    const g = groups.get(id) ?? { key, all: [], buckets: Array.from({ length: n }, () => [] as number[]) };
    const v = value(s);
    g.all.push(v);
    g.buckets[Math.min(n - 1, Math.floor((s.t - from) / step))]!.push(v);
    groups.set(id, g);
  }
  const agg = metric.aggs.includes(spec.agg) ? spec.agg : metric.aggs[0]!;
  const rows = [...groups.values()].map((g) => ({ key: g.key, total: reduce(agg, g.all), values: g.buckets.map((b) => reduce(agg, b)) })).sort((a, b) => b.total - a.total).slice(0, 50);
  return { metric: spec.metric, agg, by: spec.by, from: Math.floor(from / 1000), to: Math.floor(to / 1000), step: step / 1000, ts, rows };
}

const specError = (b: Partial<QuerySpec> | undefined): string | undefined => {
  if (!b?.metric || !metricOf(b.metric) || metricOf(b.metric).id !== b.metric) return "Unknown metric.";
  if (!metricOf(b.metric).aggs.includes(b.agg ?? "")) return `${metricOf(b.metric).label} cannot be combined with “${b.agg}”.`;
  if (!Array.isArray(b.by) || b.by.length > 3) return "Break results down by at most three things.";
  return undefined;
};

route("POST", `${O}/query`, ({ body }) => {
  const b = body as (Partial<QuerySpec> & { from?: number; to?: number }) | undefined;
  const bad = specError(b);
  if (bad) return problem(400, "Bad query", bad);
  const to = b!.to ? b!.to * 1000 : Date.now();
  const from = b!.from ? b!.from * 1000 : to - 12 * 60 * MIN;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  return json(runQuery({ metric: b!.metric!, agg: b!.agg!, by: b!.by!, filter: b!.filter ?? [], service_env: b!.service_env, env: b!.env }, from, to));
});

// -- notebooks ------------------------------------------------------------------------------------------------------
const now = () => new Date().toISOString();
const nbOf = (id: string) => db.notebooks.find((n) => n.id === id);
route("GET", `${O}/notebooks`, () => json({ items: db.notebooks }));
route("GET", `${O}/notebooks/{id}`, ({ p }) => {
  const n = nbOf(p[1]!);
  return n ? json(n) : problem(404, "Notebook not found");
});
route("POST", `${O}/notebooks`, ({ body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const lim = limitsNow().notebooks;
  if (lim === 0) return problem(403, "Not in your plan", "Notebooks are part of Observability Plus.");
  if (db.notebooks.length >= lim) return problem(409, "Limit reached", `Your plan allows ${lim} notebooks.`);
  const b = body as { name?: string; cells?: Notebook["cells"] } | undefined;
  if (!b?.name?.trim()) return problem(400, "Name needed");
  const n: Notebook = { id: `nb-${db.nextObsId++}`, name: b.name.trim(), created_by: db.me.user.display_name ?? db.me.user.username, created_at: now(), updated_at: now(), cells: b.cells ?? [] };
  db.notebooks.unshift(n);
  return json(n, 201);
});
route("PUT", `${O}/notebooks/{id}`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const n = nbOf(p[1]!);
  if (!n) return problem(404, "Notebook not found");
  const b = body as { name?: string; cells?: Notebook["cells"] } | undefined;
  if (b?.name !== undefined) {
    if (!b.name.trim()) return problem(400, "Name needed");
    n.name = b.name.trim();
  }
  if (b?.cells) n.cells = b.cells;
  n.updated_at = now();
  return json(n);
});
route("DELETE", `${O}/notebooks/{id}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!nbOf(p[1]!)) return problem(404, "Notebook not found");
  db.notebooks = db.notebooks.filter((n) => n.id !== p[1]);
  return empty();
});

// -- alerts ---------------------------------------------------------------------------------------------------------
const metricUnitText = (a: AlertRule, v: number) => `${metricOf(a.query.metric).label} ${a.op === "gt" ? ">" : "<"} ${a.threshold} over ${a.window_min} min (now ${Math.round(v)})`;

/** Check a rule against the last `window_min` minutes; the first time it turns firing it raises an `alert.fired` event. */
function evaluate(a: AlertRule): void {
  if (!a.enabled) {
    a.state = "disabled";
    return;
  }
  const to = Date.now();
  const v = runQuery({ ...a.query, by: [] }, to - a.window_min * MIN, to, to).rows[0]?.total ?? 0;
  const firing = a.op === "gt" ? v > a.threshold : v < a.threshold;
  a.value = v;
  if (firing && a.state !== "firing") {
    a.last_fired_at = now();
    const env = a.query.service_env ? allEnvs().find((e) => e.id === a.query.service_env) : undefined;
    const ev: ApiEvent = { id: db.nextEventId++, kind: "alert.fired" as ApiEvent["kind"], project_id: env?.project_id ?? null, service_env_id: env?.id ?? null, actor_kind: "system", actor_id: null, payload: { alert_id: a.id, alert: a.name, summary: metricUnitText(a, v), value: v, threshold: a.threshold }, created_at: a.last_fired_at };
    db.events.unshift(ev);
  }
  a.state = firing ? "firing" : "ok";
}

const alertOf = (id: string) => db.alerts.find((a) => a.id === id);
route("GET", `${O}/alerts`, () => {
  db.alerts.forEach(evaluate);
  return json({ items: db.alerts });
});
route("POST", `${O}/alerts`, ({ body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const lim = limitsNow().alerts;
  if (lim === 0) return problem(403, "Not in your plan", "Alerts are part of Observability Plus.");
  if (db.alerts.length >= lim) return problem(409, "Limit reached", `Your plan allows ${lim} alerts.`);
  const b = body as Partial<AlertRule> | undefined;
  if (!b?.name?.trim()) return problem(400, "Name needed");
  const bad = specError(b.query);
  if (bad) return problem(400, "Bad query", bad);
  if (typeof b.threshold !== "number" || !Number.isFinite(b.threshold)) return problem(400, "Threshold needed");
  if (!b.window_min || b.window_min < 1 || b.window_min > 1440) return problem(400, "Window must be between 1 and 1440 minutes");
  const a: AlertRule = { id: `al-${db.nextObsId++}`, name: b.name.trim(), query: { ...b.query!, by: [] }, window_min: b.window_min, op: b.op === "lt" ? "lt" : "gt", threshold: b.threshold, enabled: true, state: "ok", created_at: now() };
  evaluate(a);
  db.alerts.unshift(a);
  return json(a, 201);
});
route("PATCH", `${O}/alerts/{id}`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const a = alertOf(p[1]!);
  if (!a) return problem(404, "Alert not found");
  const b = body as { enabled?: boolean } | undefined;
  if (typeof b?.enabled === "boolean") a.enabled = b.enabled;
  evaluate(a);
  return json(a);
});
route("DELETE", `${O}/alerts/{id}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!alertOf(p[1]!)) return problem(404, "Alert not found");
  db.alerts = db.alerts.filter((a) => a.id !== p[1]);
  return empty();
});
