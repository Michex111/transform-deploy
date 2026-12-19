import { allDeployments, buildOf, targetsOf, db, metrics, mockBuildLines, pushesFor, runtimeLines } from "./data";

export const MOCK = import.meta.env.VITE_MOCK === "1" || (typeof localStorage !== "undefined" && localStorage.getItem("mock") === "1");
export const MOCK_SESSION_KEY = "mock_session";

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
  re: RegExp;
  fn: Handler;
  delay: number;
}

/** The route table. Phases register their endpoints with `route()`; `{x}` segments become `p[]` entries. */
const routes: Route[] = [];
export function route(method: string, pattern: string, fn: Handler, delay = 220) {
  const re = new RegExp("^" + pattern.replace(/\{[^}]+\}/g, "([^/]+)") + "$");
  routes.push({ method, re, fn, delay });
}
const O = "/api/v1/orgs/{org}";

route("GET", "/api/v1/me", () => json(db.me), 80);
route("GET", "/api/v1/orgs", () => json({ items: [db.org] }));
route("GET", `${O}/projects`, () => json({ items: db.projects }));
route("GET", `${O}/projects/{id}`, ({ p }) => {
  const pr = db.projects.find((x) => x.id === p[1]);
  if (!pr) return problem(404, "Project not found");
  const envs = db.serviceEnvs[pr.id] ?? [];
  const services = [...new Map(envs.map((e) => [e.service_id, { id: e.service_id, name: e.service_name, type: e.service_type, status: e.service_status }])).values()];
  return json({ project: pr, environments: db.environments[pr.id] ?? [], services });
});
route("GET", `${O}/projects/{id}/pushes`, ({ p }) => json({ items: pushesFor(p[1]!) }));
route("GET", `${O}/projects/{id}/service-envs`, ({ p }) => json({ items: db.serviceEnvs[p[1]!] ?? [] }));
route("GET", `${O}/service-envs/{id}/deployments`, ({ p }) => json({ items: db.deployments[p[1]!] ?? [] }));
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
  const d = allDeployments().find((x) => x.build_id === p[1]);
  return ndjson(mockBuildLines(p[1]!, d?.status === "failed", d?.status === "in_progress" ? 6 : 999));
});
route("GET", `${O}/builds/{id}`, ({ p }) => {
  const d = allDeployments().find((x) => x.build_id === p[1]);
  return d ? json(buildOf(d)) : problem(404, "Build not found");
});
route(
  "GET",
  `${O}/service-envs/{id}/logs`,
  ({ q }) => {
    const search = (q.get("q") ?? "").toLowerCase();
    const tail = Number(q.get("tail") ?? 200);
    const scoped = q.get("deployment_id"); // lines written while that deployment was the newest: an older one has fewer
    const lines = runtimeLines(Date.now(), Math.min(tail, 200));
    return ndjson((scoped && scoped !== db.serviceEnvs["p-1"]?.[0]?.current_deployment_id ? lines.slice(0, 40) : lines).filter((l) => !search || l.data.toLowerCase().includes(search)));
  },
  120,
);
route("GET", `${O}/service-envs/{id}/metrics`, ({ q }) => {
  const to = Number(q.get("to") ?? Math.floor(Date.now() / 1000));
  const from = Number(q.get("from") ?? to - 3600);
  const step = Number(q.get("step") ?? Math.max(15, Math.floor((to - from) / 120)));
  return json(metrics((q.get("series") ?? "").split(",").filter(Boolean), from, to, step));
});

/** Serve a request from the in-browser mock backend. Unknown routes are a 404 problem. */
export async function mockFetch(method: string, path: string, body?: unknown): Promise<Response> {
  const u = new URL(path, "http://mock");
  if (u.pathname === "/api/v1/session" && method === "DELETE") {
    localStorage.removeItem(MOCK_SESSION_KEY);
    return new Response(null, { status: 204 });
  }
  if (u.pathname === "/healthz") return json({ status: "ok" });
  if (localStorage.getItem(MOCK_SESSION_KEY) !== "1") return wait(problem(401, "Not signed in"), 60);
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
