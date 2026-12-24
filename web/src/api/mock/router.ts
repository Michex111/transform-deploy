import { allDeployments, targetsOf, db, metrics, mockBuildLines, nextRuntimeLine, runtimeLinesBetween, type MockLogFilter } from "./data";
import { advance, buildsOfService, findBuild, pushes } from "./pipeline";

import { MOCK_SESSION_KEY } from "../mock-flag";

export { MOCK, MOCK_SESSION_KEY } from "../mock-flag";

export const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const ndjson = (rows: unknown[]) => new Response(rows.map((l) => JSON.stringify(l)).join("\n") + "\n", { headers: { "Content-Type": "application/x-ndjson" } });
export const problem = (status: number, title: string, detail?: string) => new Response(JSON.stringify({ title, status, detail }), { status, headers: { "Content-Type": "application/problem+json" } });
export const empty = () => new Response(null, { status: 204 });
const wait = <T>(v: T, ms = 220) => new Promise<T>((r) => setTimeout(() => r(v), ms));

export interface Ctx {
  /** Path parameters in the order they appear in the pattern (org first). */
  p: string[];
  q: URLSearchParams;
  body: unknown;
}
type Handler = (c: Ctx) => Response | Promise<Response>;
interface Route {
  method: string;
  /** The pattern as registered, e.g. `/api/v1/orgs/{org}/projects/{id}`. */
  pattern: string;
  re: RegExp;
  fn: Handler;
  delay: number;
}

/** The route table. Phases register their endpoints with `route()`; `{x}` segments become `p[]` entries. */
const routes: Route[] = [];
export function route(method: string, pattern: string, fn: Handler, delay = 220) {
  const re = new RegExp("^" + pattern.replace(/\{[^}]+\}/g, "([^/]+)") + "$");
  routes.push({ method, pattern, re, fn, delay });
}
/** Every registered method and path template (the contract test compares them with openapi.yaml). */
export const mockRoutes = () => routes.map((r) => ({ method: r.method, pattern: r.pattern }));
const O = "/api/v1/orgs/{org}";

route("GET", "/api/v1/me", () => {
  const gh = db.account.identities.find((i) => i.provider === "github");
  return json({ ...db.me, github: gh ? { login: gh.label } : null });
}, 80);
route("GET", "/api/v1/orgs", () => json({ items: [db.org] }));
route("POST", "/api/v1/orgs", ({ body }) => {
  const { name, slug } = body as { name: string; slug: string };
  if (slug === db.org.slug) return new Response(JSON.stringify({ title: "Conflict", status: 409, detail: "that slug is already in use", code: "slug_taken" }), { status: 409 });
  const org = { ...db.org, id: crypto.randomUUID(), name, slug };
  db.me.orgs = [...db.me.orgs, { org, role: "owner" }];
  return json(org, 201);
});
route("GET", `${O}/projects`, () => json({ items: db.projects }));
route("GET", `${O}/projects/{id}`, ({ p }) => {
  const pr = db.projects.find((x) => x.id === p[1]);
  if (!pr) return problem(404, "Project not found");
  const envs = db.serviceEnvs[pr.id] ?? [];
  const services = [...new Map(envs.map((e) => [e.service_id, { id: e.service_id, name: e.service_name, type: e.service_type, status: e.service_status }])).values()];
  return json({ project: pr, environments: db.environments[pr.id] ?? [], services });
});
route("GET", `${O}/projects/{id}/pushes`, ({ p }) => json({ items: pushes(p[1]!) }));
route("GET", `${O}/services/{id}/builds`, ({ p }) => json({ items: buildsOfService(p[1]!) }));
route("GET", `${O}/projects/{id}/service-envs`, ({ p, q }) => (advance(), json({ items: (db.serviceEnvs[p[1]!] ?? []).filter((e) => !e.deleted || q.get("include_deleted") === "true") })));
route("GET", `${O}/service-envs/{id}/deployments`, ({ p, q }) => (advance(), json({ items: (db.deployments[p[1]!] ?? []).slice(0, Number(q.get("limit") ?? 50)) })));
route("GET", `${O}/deployments/{id}`, ({ p }) => {
  const d = allDeployments().find((x) => x.id === p[1]);
  if (!d) return problem(404, "Deployment not found");
  const events = [
    { id: 1, kind: "queued", message: "Queued by push to main", created_at: d.created_at },
    { id: 2, kind: "build", message: "Build started on builder-1", created_at: d.started_at ?? d.created_at },
    ...(d.finished_at ? [{ id: 3, kind: d.status === "failed" ? "failed" : "ready", message: d.status === "failed" ? (d.error ?? "failed") : "Health check passed", created_at: d.finished_at }] : []),
  ];
  return json({ deployment: d, targets: targetsOf(d), events });
});
route("GET", `${O}/builds/{id}/logs`, ({ p }) => {
  const status = findBuild(p[1]!)?.build.status;
  return ndjson(mockBuildLines(p[1]!, status === "failed", status === "running" ? 6 : status === "queued" ? 0 : 999));
});
route("GET", `${O}/builds/{id}`, ({ p }) => {
  const b = findBuild(p[1]!)?.build;
  return b ? json(b) : problem(404, "Build not found");
});
const instancesOf = (seId: string) => (seId === "se-1" ? 2 : 1);
function mockLogFilter(q: URLSearchParams): MockLogFilter {
  return { q: q.get("q"), stream: q.get("stream"), instance: q.get("instance") == null ? null : Number(q.get("instance")) };
}
route(
  "GET",
  `${O}/service-envs/{id}/logs`,
  ({ p, q }) => {
    if (Object.values(db.serviceEnvs).flat().find((e) => e.id === p[1])?.service_type === "static") return ndjson([]); // a static site runs no containers
    const now = Date.now();
    const since = q.get("since") ? Number(q.get("since")) * 1000 : now - 24 * 3600_000;
    const until = q.get("until") ? Number(q.get("until")) * 1000 : now + 1;
    const tail = Math.min(Number(q.get("tail") ?? 100), 5000) || 5000;
    const scoped = q.get("deployment_id"); // lines written while that deployment was the newest: an older one has fewer
    const lines = runtimeLinesBetween(since, until, scoped && scoped !== "d-1" ? Math.min(tail, 40) : tail, instancesOf(p[1]!), mockLogFilter(q));
    return ndjson(lines);
  },
  120,
);
route("GET", `${O}/service-envs/{id}/metrics`, ({ q }) => {
  const to = Number(q.get("to") ?? Math.floor(Date.now() / 1000));
  const from = Number(q.get("from") ?? to - 3600);
  const step = Number(q.get("step") ?? Math.max(15, Math.floor((to - from) / 120)));
  const instance = q.get("instance");
  return json(metrics((q.get("series") ?? "").split(",").filter(Boolean), from, to, step, instance === null ? undefined : Number(instance)));
});

/** Serve a request from the in-browser mock backend. Unknown routes are a 404 problem. */
/** Paths that answer 500, to try how a page behaves when loading fails (tests fill it; `openApp` empties it). */
export const mockFailures: (RegExp | { match: RegExp; status: number; code: string; detail: string })[] = [];

export async function mockFetch(method: string, path: string, body?: unknown): Promise<Response> {
  const u = new URL(path, "http://mock");
  if (u.pathname === "/api/v1/session" && method === "DELETE") {
    localStorage.removeItem(MOCK_SESSION_KEY);
    return new Response(null, { status: 204 });
  }
  if (u.pathname === "/healthz") return json({ status: "ok" });
  // The sign-in pages' own requests are what gets you a session.
  if (!u.pathname.startsWith("/api/v1/auth/") && localStorage.getItem(MOCK_SESSION_KEY) !== "1") return wait(problem(401, "Not signed in"), 60);
  const failure = mockFailures.find((f) => (f instanceof RegExp ? f : f.match).test(`${method} ${u.pathname}`));
  if (failure instanceof RegExp) return wait(problem(500, "Internal error", "The database is unavailable."), 20);
  if (failure) return wait(new Response(JSON.stringify({ title: failure.detail, status: failure.status, detail: failure.detail, code: failure.code }), { status: failure.status }), 20);
  for (const r of routes) {
    if (r.method !== method) continue;
    const m = u.pathname.match(r.re);
    if (m) return wait(await r.fn({ p: m.slice(1), q: u.searchParams, body }), r.delay);
  }
  return wait(problem(404, `mock: no route for ${method} ${u.pathname}`));
}

/** A running build emits its remaining lines over time (the live build-log stream in mock mode). */
export function mockLiveBuild(buildId: string, onLine: (l: { seq: number; at: string; stream: string; line: string }) => void, onEnd: () => void): () => void {
  const all = mockBuildLines(buildId, false);
  let i = 6;
  const id = setInterval(() => {
    const l = all[i];
    if (!l) {
      clearInterval(id);
      onEnd();
      return;
    }
    onLine({ ...l, at: new Date().toISOString() });
    i++;
  }, 900);
  return () => clearInterval(id);
}

/** Following a service's logs: each new line the service writes arrives about every couple of seconds. */
export function mockFollowLogs(seId: string, query: URLSearchParams, onLine: (l: { id: number; ts: string; stream: string; instance: number; data: string }) => void): () => void {
  let last = Date.now();
  const t = setInterval(() => {
    const now = Date.now();
    for (let l = nextRuntimeLine(last, now, instancesOf(seId), mockLogFilter(query)); l; l = nextRuntimeLine(l.id, now, instancesOf(seId), mockLogFilter(query))) {
      onLine(l);
      last = l.id;
    }
    last = Math.max(last, now - 1);
  }, 1000);
  return () => clearInterval(t);
}
