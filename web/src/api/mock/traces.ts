/**
 * Fake distributed traces. Time is cut into 10-second slots; whether a slot holds a trace, and what that trace looks like, is
 * a pure function of (service environment, slot), so the same trace is there every time it is asked for, in any range, and a
 * trace id is enough to build it again.
 */
import { matchSpan, parseTraceQuery, FILTER_KEYS, type Span, type Trace, type TraceFacets, type TraceRow } from "@/lib/traces";
import { db } from "./data";
import { json, problem, route } from "./router";

const SLOT = 10_000;
const mulberry = (a: number) => () => {
  a |= 0;
  a = (a + 0x6d2b79f5) | 0;
  let t = Math.imul(a ^ (a >>> 15), 1 | a);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const hash = (s: string) => [...s].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7);
const hex = (r: () => number, n: number) => Array.from({ length: n }, () => Math.floor(r() * 16).toString(16)).join("");
const between = (r: () => number, lo: number, hi: number) => lo + r() * (hi - lo);
const pick = <T,>(r: () => number, xs: readonly T[]) => xs[Math.floor(r() * xs.length)]!;

const envOf = (seId: string) => Object.values(db.serviceEnvs).flat().find((e) => e.id === seId);

interface Endpoint {
  method: string;
  route: string;
  paths: string[];
  /** What it does besides answering: database, cache and outgoing calls. */
  steps: ("auth" | "db" | "cache" | "payment")[];
  status?: number;
}
const API: Endpoint[] = [
  { method: "GET", route: "/v1/orders", paths: ["/v1/orders"], steps: ["auth", "db"] },
  { method: "POST", route: "/v1/orders", paths: ["/v1/orders"], steps: ["auth", "db", "payment"] },
  { method: "GET", route: "/v1/orders/:id", paths: ["/v1/orders/8812", "/v1/orders/9034"], steps: ["auth", "db"] },
  { method: "GET", route: "/v1/users/:id", paths: ["/v1/users/17", "/v1/users/203"], steps: ["auth", "db"] },
  { method: "GET", route: "/v1/catalog", paths: ["/v1/catalog"], steps: ["cache", "db"] },
  { method: "GET", route: "/healthz", paths: ["/healthz"], steps: [] },
];
const WEB: Endpoint[] = [
  { method: "GET", route: "/", paths: ["/"], steps: [] },
  { method: "GET", route: "/pricing", paths: ["/pricing"], steps: [] },
  { method: "GET", route: "/blog/:slug", paths: ["/blog/launch", "/blog/roadmap"], steps: [] },
];

/** The trace in a slot, or nothing. */
export function traceAt(seId: string, slot: number): Trace | undefined {
  const r = mulberry(hash(seId) ^ Math.imul(slot, 2654435761));
  const density = seId === "se-1" ? 0.5 : seId === "se-2" ? 0.3 : 0.1;
  if (r() > density) return undefined;
  const env = envOf(seId);
  const service = env?.service_name ?? "service";
  const eps = seId === "se-2" ? WEB : seId === "se-1" ? API : [{ method: "GET", route: "/", paths: ["/"], steps: [] } as Endpoint];
  const ep = pick(r, eps);
  const path = pick(r, ep.paths);
  const start = slot * SLOT + Math.floor(r() * SLOT);
  const traceId = `${slot.toString(16).padStart(8, "0")}${hex(r, 24)}`;
  const failed = ep.steps.includes("db") && r() < 0.05;
  const spans: Span[] = [];
  const root: Span = { trace_id: traceId, span_id: hex(r, 16), parent_id: null, name: `${ep.method} ${ep.route}`, service, kind: "server", status: "ok", start, duration_ms: 0, attributes: { "http.method": ep.method, "http.route": ep.route, "url.path": path, "http.status_code": "200", "service.name": service, "deployment.environment": env?.environment_name ?? "production" } };
  spans.push(root);
  let at = start + between(r, 0.5, 2);
  const child = (name: string, svc: string, kind: Span["kind"], ms: number, attrs: Record<string, string>, error = false) => {
    spans.push({ trace_id: traceId, span_id: hex(r, 16), parent_id: root.span_id, name, service: svc, kind, status: error ? "error" : "ok", start: at, duration_ms: Math.round(ms * 100) / 100, attributes: { "service.name": svc, ...attrs, ...(error ? { "error.message": "query timed out after 30s" } : {}) } });
    at += ms + between(r, 0.2, 1.2);
  };
  for (const step of ep.steps) {
    if (step === "auth") child("auth.verify", service, "internal", between(r, 1.5, 6), { "auth.scheme": "bearer" });
    if (step === "cache") child("cache.get catalog", "redis", "client", between(r, 0.4, 2), { "db.system": "redis", "db.operation": "GET" });
    if (step === "db") {
      const bad = failed && ep.steps.indexOf("db") === ep.steps.lastIndexOf("db");
      child(`SELECT ${ep.route.split("/")[2] ?? "items"}`, "postgres", "client", bad ? between(r, 3000, 3200) : between(r, 4, 40), { "db.system": "postgresql", "db.statement": `SELECT * FROM ${ep.route.split("/")[2] ?? "items"} WHERE id = $1`, "db.operation": "SELECT" }, bad);
    }
    if (step === "payment") child("POST /charge", "payments-api", "client", between(r, 20, 90), { "http.method": "POST", "http.url": "https://payments.example/charge", "http.status_code": "200" });
  }
  root.duration_ms = Math.round((at - start + between(r, 1, 5)) * 100) / 100;
  if (failed) {
    root.status = "error";
    root.attributes["http.status_code"] = "500";
  }
  return { trace_id: traceId, spans };
}

/** The traces of a window, newest first. A long window is thinned to about 800 slots. */
export function tracesIn(seId: string, from: number, to: number): Trace[] {
  const a = Math.floor(from / SLOT);
  const b = Math.floor(to / SLOT);
  const k = Math.max(1, Math.ceil((b - a + 1) / 800));
  const out: Trace[] = [];
  for (let slot = b - (b % k); slot >= a; slot -= k) {
    const t = traceAt(seId, slot);
    if (t && t.spans[0]!.start >= from && t.spans[0]!.start <= to) out.push(t);
  }
  return out.sort((x, y) => y.spans[0]!.start - x.spans[0]!.start);
}

const rowOf = (t: Trace): TraceRow => {
  const r = t.spans[0]!;
  return { trace_id: t.trace_id, start: r.start, method: r.attributes["http.method"]!, route: r.attributes["http.route"]!, path: r.attributes["url.path"]!, status_code: Number(r.attributes["http.status_code"]), duration_ms: r.duration_ms, span_count: t.spans.length, error: t.spans.some((s) => s.status === "error") };
};

const O = "/api/v1/orgs/{org}/service-envs/{id}";
const known = (id: string) => !!envOf(id);
const csv = (q: URLSearchParams, k: string) => q.getAll(k).flatMap((v) => v.split(",")).filter(Boolean);
const bump = (f: Record<string, number>, k: string) => (f[k] = (f[k] ?? 0) + 1);

/**
 * GET …/traces?from&to&list=spans|traces&q&status&kind&service&span&method&route&path&limit.
 * `from` and `to` are epoch seconds. `facets` count the window's spans (or traces) before the facet filters, so the filter
 * lists still show what else could be picked.
 */
route("GET", `${O}/traces`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const to = q.get("to") ? Number(q.get("to")) * 1000 : Date.now();
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 3600_000;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const list = q.get("list") === "traces" ? "traces" : "spans";
  const parsed = parseTraceQuery(q.get("q") ?? "");
  if ("error" in parsed) return problem(400, "Bad search", parsed.error);
  const limit = Math.min(Number(q.get("limit") ?? 100) || 100, 200);
  const want = Object.fromEntries(FILTER_KEYS.map((k) => [k, csv(q, k)])) as Record<(typeof FILTER_KEYS)[number], string[]>;
  const facets: TraceFacets = { status: {}, kind: {}, service: {}, span: {}, method: {}, route: {}, path: {} };
  const items: (Span | TraceRow)[] = [];
  let total = 0;
  for (const t of tracesIn(p[1]!, from, to)) {
    const row = rowOf(t);
    const root = { method: row.method, route: row.route, path: row.path };
    if (list === "traces") {
      const spanHit = t.spans.some((s) => matchSpan(s, root, parsed.terms));
      if (!spanHit) continue;
      bump(facets.status, row.error ? "error" : "ok");
      bump(facets.method, row.method);
      bump(facets.route, row.route);
      bump(facets.path, row.path);
      const pass = (k: "status" | "method" | "route" | "path", v: string) => !want[k].length || want[k].includes(v);
      if (!pass("status", row.error ? "error" : "ok") || !pass("method", row.method) || !pass("route", row.route) || !pass("path", row.path)) continue;
      total++;
      items.push(row);
    } else {
      for (const s of t.spans) {
        if (!matchSpan(s, root, parsed.terms)) continue;
        bump(facets.status, s.status);
        bump(facets.kind, s.kind);
        bump(facets.service, s.service);
        bump(facets.span, s.name);
        const pass = (k: "status" | "kind" | "service" | "span", v: string) => !want[k].length || want[k].includes(v);
        if (!pass("status", s.status) || !pass("kind", s.kind) || !pass("service", s.service) || !pass("span", s.name)) continue;
        total++;
        items.push(s);
      }
    }
  }
  items.sort((a, b) => ("start" in b ? b.start : 0) - ("start" in a ? a.start : 0));
  return json({ list, total, items: items.slice(0, limit), facets });
});

/** GET …/traces/{trace}: every span of one trace. */
route("GET", `${O}/traces/{trace}`, ({ p }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const id = p[2]!;
  const slot = /^[0-9a-f]{8}/.test(id) ? parseInt(id.slice(0, 8), 16) : NaN;
  const t = Number.isFinite(slot) ? traceAt(p[1]!, slot) : undefined;
  return t && t.trace_id === id ? json(t) : problem(404, "Trace not found");
});

/** GET …/tracing/config: where an app sends its spans (OTLP over HTTP) and the token that lets it. */
route("GET", `${O}/tracing/config`, ({ p }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  return json({ endpoint: "https://otel.acme.example/v1/traces", protocol: "http/protobuf", token: `otlp_${hex(mulberry(hash(p[1]!)), 32)}` });
});
