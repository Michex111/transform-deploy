/*
 * A tiny in-browser control plane for developing the dashboard without a backend.
 * Turn it on with `npm run dev:mock` (VITE_MOCK=1) or `localStorage.mock = "1"`.
 * It serves the same shapes as control-plane/api/openapi.yaml, for one org ("acme").
 */
import type { Build, Deployment, MetricsResult, Me, Project, ServiceEnv } from "./types";

export const MOCK = import.meta.env.VITE_MOCK === "1" || (typeof localStorage !== "undefined" && localStorage.getItem("mock") === "1");
export const MOCK_SESSION_KEY = "mock_session";

const ORG = { id: "org-1", slug: "acme", name: "Acme", created_at: "2026-01-10T09:00:00Z" };
const ME: Me = {
  user: { id: "u-1", username: "ada", email: "ada@example.com", display_name: "Ada Lovelace" },
  orgs: [{ org: ORG, role: "owner" }],
  auth_method: "session",
  is_platform_admin: false,
  csrf_token: "mock-csrf",
};

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();

const PROJECTS: Project[] = [
  { id: "p-1", provider: "github", full_name: "acme/storefront", default_branch: "main", config_path: "transform.yaml", created_at: ago(60 * 24 * 40) },
  { id: "p-2", provider: "github", full_name: "acme/docs-site", default_branch: "main", config_path: "transform.yaml", created_at: ago(60 * 24 * 12) },
];

const se = (id: string, service: string, type: "container" | "static", env: string, sha: string, depId: string | null, buildId: string | null, extra: Partial<ServiceEnv> = {}): ServiceEnv => ({
  id, service_id: `svc-${service}`, service_name: service, service_type: type, service_status: "active",
  environment_id: `env-${env}`, environment_name: env, env_version: 3, deployed_sha: sha, current_build_id: buildId,
  current_deployment_id: depId, host: "host-1", port: type === "container" ? 8000 : null, ...extra,
});

const SERVICE_ENVS: Record<string, ServiceEnv[]> = {
  "p-1": [
    se("se-1", "api", "container", "production", "86ea0e9c1f", "d-1", "b-1"),
    se("se-2", "web", "static", "production", "86ea0e9c1f", "d-5", "b-5"),
    se("se-3", "api", "container", "staging", "ac6e028b77", "d-7", "b-7"),
  ],
  "p-2": [se("se-4", "site", "static", "production", "4f2a9d0e11", "d-9", "b-9")],
};

const dep = (id: string, seId: string, buildId: string, status: Deployment["status"], sha: string, minAgo: number, secs: number, trigger: Deployment["trigger"] = "push", error?: string): Deployment => ({
  id, service_env_id: seId, build_id: buildId, trigger, status, sha, force: false, cancel_requested: false, push_id: trigger === "push" ? `push-${id}` : null,
  error: error ?? null, created_at: ago(minAgo), started_at: ago(minAgo),
  finished_at: status === "in_progress" || status === "pending" ? null : new Date(Date.now() - minAgo * 60_000 + secs * 1000).toISOString(),
});

const DEPLOYMENTS: Record<string, Deployment[]> = {
  "se-1": [
    dep("d-0", "se-1", "b-0", "in_progress", "e91b3c4a02", 1, 0),
    dep("d-1", "se-1", "b-1", "succeeded", "86ea0e9c1f", 95, 41),
    dep("d-2", "se-1", "b-2", "failed", "ac6e028b77", 60 * 5, 23, "push", "build failed: exit status 1"),
    dep("d-3", "se-1", "b-3", "succeeded", "81cbd17f30", 60 * 26, 38, "push"),
    dep("d-4", "se-1", "b-4", "superseded", "5d12a70ec9", 60 * 50, 36, "rollback"),
  ],
  "se-2": [dep("d-5", "se-2", "b-5", "succeeded", "86ea0e9c1f", 95, 52), dep("d-6", "se-2", "b-6", "skipped", "81cbd17f30", 60 * 26, 0)],
  "se-3": [dep("d-7", "se-3", "b-7", "succeeded", "ac6e028b77", 60 * 3, 44, "manual")],
  "se-4": [dep("d-9", "se-4", "b-9", "succeeded", "4f2a9d0e11", 60 * 8, 19)],
};

const ALL_DEPLOYMENTS = Object.values(DEPLOYMENTS).flat();
const MESSAGES: Record<string, string> = {
  "d-0": "feat: stream order status over SSE",
  "d-1": "fix: round cart totals to cents",
  "d-2": "refactor: split orders service",
  "d-3": "feat: add product search endpoint",
  "d-5": "fix: round cart totals to cents",
  "d-6": "feat: add product search endpoint",
  "d-9": "docs: add self-hosting guide",
};
const pushesFor = (projectId: string) =>
  (SERVICE_ENVS[projectId] ?? []).flatMap((e) => DEPLOYMENTS[e.id] ?? []).filter((d) => d.push_id).map((d, i) => ({
    id: d.push_id!, seq: i + 1, ref: "refs/heads/main", before_sha: "0".repeat(10), after_sha: d.sha, pusher: "ada",
    message: MESSAGES[d.id] ?? "chore: update dependencies", status: "resolved", source: "webhook", received_at: d.created_at, decisions: [],
  }));
const buildOf = (d: Deployment): Build => ({
  id: d.build_id, service_id: "svc", status: d.status === "in_progress" ? "running" : d.status === "failed" ? "failed" : d.status === "skipped" ? "canceled" : "succeeded",
  sha: d.sha, content_key: "ck-" + d.sha, image: d.status === "succeeded" ? `registry.local/acme/api:${d.sha.slice(0, 7)}` : null,
  image_size: 84_000_000, attempts: 1, cancel_requested: false, log_bytes: 4200, log_truncated: false,
  failure: d.status === "failed" ? "build" : null, error: d.error, created_at: d.created_at, started_at: d.started_at, finished_at: d.finished_at,
});

// -- logs ---------------------------------------------------------------------------------------------------------

/** Build log text for a deployment, `n` lines of it (a running build shows only the first few). */
export function mockBuildLines(buildId: string, failed: boolean, upTo = 999): { seq: number; at: string; stream: string; line: string }[] {
  const t0 = upTo < 999 ? Date.now() - 12_000 : Date.now() - 95 * 60_000; // a running build started seconds ago
  const lines = [
    "Running build in builder-1 (microVM, 2 vCPU, 4 GiB)",
    "Cloning github.com/acme/storefront (Branch: main, Commit: 86ea0e9)",
    "Cloning completed: 612ms",
    "Restoring build cache from previous deployment",
    "Build cache restored: 1.4s",
    "Step 1/8 : FROM node:22-alpine",
    "Step 2/8 : WORKDIR /app",
    "Step 3/8 : COPY package.json pnpm-lock.yaml ./",
    "WARNING: lockfile is older than package.json; resolving without --frozen-lockfile",
    "Step 4/8 : RUN pnpm install --prod",
    "Progress: resolved 412, reused 398, downloaded 14, added 412, done",
    "Step 5/8 : COPY . .",
    "Step 6/8 : RUN pnpm build",
    "> storefront-api@1.4.0 build /app",
    "> tsc -p tsconfig.build.json",
    ...(failed ? ["src/orders/service.ts(88,14): error TS2322: Type 'string' is not assignable to type 'number'.", "ERROR: process \"/bin/sh -c pnpm build\" did not complete successfully: exit code 2"] : ["Build completed in 11.2s"]),
    ...(failed ? [] : ["Step 7/8 : EXPOSE 8000", "Step 8/8 : CMD [\"node\", \"dist/server.js\"]", "Pushing image registry.local/acme/api:86ea0e9", "Pushed: sha256:9c1d…e41f (84 MB)", "Deploying to host-1…", "Health check passed on :8000/healthz", "Deployment completed"]),
  ];
  return lines.slice(0, upTo).map((line, i) => ({ seq: i + 1, at: new Date(t0 + i * 1900 + (buildId.length % 7) * 11).toISOString(), stream: "stdout", line }));
}

const REQS = ["GET /api/products 200 12ms", "GET /api/products/42 200 8ms", "POST /api/cart 201 31ms", "GET /healthz 200 1ms", "GET /api/orders 200 24ms", "POST /api/checkout 502 1043ms"];
function runtimeLines(now: number, n: number) {
  return Array.from({ length: n }, (_, i) => {
    const at = now - (n - i) * 2300;
    const r = REQS[(Math.floor(at / 2300) * 7) % REQS.length]!;
    const bad = r.includes(" 502 ");
    const data = bad ? `ERROR upstream payment provider timed out after 1000ms (${r})` : r;
    return { id: at, ts: new Date(at).toISOString(), stream: bad ? "stderr" : "stdout", instance: 0, data: data + "\n" };
  });
}

// -- metrics ------------------------------------------------------------------------------------------------------

function metrics(names: string[], from: number, to: number, step: number): MetricsResult {
  const defs: Record<string, [string, (x: number) => number]> = {
    cpu: ["percent", (x) => 18 + 12 * Math.sin(x / 9) + 6 * Math.sin(x / 2.3)],
    memory: ["bytes", (x) => 210e6 + 30e6 * Math.sin(x / 15) + x * 0.2e6],
    memory_limit: ["bytes", () => 512 * 2 ** 20],
    requests: ["per_second", (x) => 40 + 22 * Math.sin(x / 7) + 8 * Math.sin(x / 1.7)],
    status_2xx: ["per_second", (x) => 36 + 20 * Math.sin(x / 7)],
    status_4xx: ["per_second", (x) => Math.max(0, 2 + 1.5 * Math.sin(x / 5))],
    status_5xx: ["per_second", (x) => (Math.sin(x / 11) > 0.92 ? 3 : 0)],
    latency_p50: ["seconds", (x) => 0.018 + 0.006 * Math.sin(x / 8)],
    latency_p95: ["seconds", (x) => 0.09 + 0.04 * Math.sin(x / 6)],
    latency_p99: ["seconds", (x) => 0.22 + 0.1 * Math.sin(x / 5)],
    network_rx: ["bytes_per_second", (x) => 120e3 + 60e3 * Math.sin(x / 6)],
    network_tx: ["bytes_per_second", (x) => 480e3 + 160e3 * Math.sin(x / 6)],
  };
  const series = names.filter((n) => n in defs).map((n) => {
    const [unit, f] = defs[n]!;
    const points: (number | null)[][] = [];
    for (let t = from, i = 0; t < to; t += step, i++) points.push([t, Math.max(0, f(i))]);
    return { name: n as MetricsResult["series"][number]["name"], unit, points };
  });
  return { from, to, step_seconds: step, resolution_seconds: 60, series };
}

// -- router -------------------------------------------------------------------------------------------------------

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const problem = (status: number, title: string) => new Response(JSON.stringify({ title, status }), { status, headers: { "Content-Type": "application/problem+json" } });
const wait = <T>(v: T, ms = 220) => new Promise<T>((r) => setTimeout(() => r(v), ms));

export async function mockFetch(method: string, path: string): Promise<Response> {
  const u = new URL(path, "http://mock");
  const p = u.pathname;
  const signedIn = localStorage.getItem(MOCK_SESSION_KEY) === "1";
  if (p === "/api/v1/session" && method === "DELETE") {
    localStorage.removeItem(MOCK_SESSION_KEY);
    return new Response(null, { status: 204 });
  }
  if (!signedIn) return wait(problem(401, "Not signed in"), 60);
  let m: RegExpMatchArray | null;
  if (p === "/api/v1/me") return wait(json(ME), 80);
  if (p === "/api/v1/orgs") return wait(json({ items: [ORG] }));
  if ((m = p.match(/^\/api\/v1\/orgs\/[^/]+\/projects$/))) return wait(json({ items: PROJECTS }));
  if ((m = p.match(/^\/api\/v1\/orgs\/[^/]+\/projects\/([^/]+)$/))) {
    const pr = PROJECTS.find((x) => x.id === m![1]);
    if (!pr) return wait(problem(404, "Project not found"));
    const envs = SERVICE_ENVS[pr.id] ?? [];
    const services = [...new Map(envs.map((e) => [e.service_id, { id: e.service_id, name: e.service_name, type: e.service_type, status: e.service_status }])).values()];
    const environments = [...new Set(envs.map((e) => e.environment_name))].map((n) => ({ id: `env-${n}`, name: n, branch: n === "production" ? "main" : n }));
    return wait(json({ project: pr, environments, services }));
  }
  if ((m = p.match(/\/projects\/([^/]+)\/pushes$/))) return wait(json({ items: pushesFor(m[1]!) }));
  if ((m = p.match(/\/projects\/([^/]+)\/service-envs$/))) return wait(json({ items: SERVICE_ENVS[m[1]!] ?? [] }));
  if ((m = p.match(/\/service-envs\/([^/]+)\/deployments$/))) return wait(json({ items: DEPLOYMENTS[m[1]!] ?? [] }));
  if ((m = p.match(/\/deployments\/([^/]+)$/))) {
    const d = ALL_DEPLOYMENTS.find((x) => x.id === m![1]);
    if (!d) return wait(problem(404, "Deployment not found"));
    const events = [
      { id: 1, kind: "queued", message: "Queued by push to main", created_at: d.created_at },
      { id: 2, kind: "build", message: "Build started on builder-1", created_at: d.started_at ?? d.created_at },
      ...(d.finished_at ? [{ id: 3, kind: d.status === "failed" ? "failed" : "ready", message: d.status === "failed" ? (d.error ?? "failed") : "Health check passed", created_at: d.finished_at }] : []),
    ];
    return wait(json({ deployment: d, targets: [], events }));
  }
  if ((m = p.match(/\/builds\/([^/]+)\/logs$/))) {
    const d = ALL_DEPLOYMENTS.find((x) => x.build_id === m![1]);
    const ls = mockBuildLines(m[1]!, d?.status === "failed", d?.status === "in_progress" ? 6 : 999);
    return wait(new Response(ls.map((l) => JSON.stringify(l)).join("\n") + "\n", { headers: { "Content-Type": "application/x-ndjson" } }));
  }
  if ((m = p.match(/\/builds\/([^/]+)$/))) {
    const d = ALL_DEPLOYMENTS.find((x) => x.build_id === m![1]);
    return d ? wait(json(buildOf(d))) : wait(problem(404, "Build not found"));
  }
  if ((m = p.match(/\/service-envs\/([^/]+)\/logs$/))) {
    const q = (u.searchParams.get("q") ?? "").toLowerCase();
    const tail = Number(u.searchParams.get("tail") ?? 200);
    const ls = runtimeLines(Date.now(), Math.min(tail, 200)).filter((l) => !q || l.data.toLowerCase().includes(q));
    return wait(new Response(ls.map((l) => JSON.stringify(l)).join("\n") + "\n", { headers: { "Content-Type": "application/x-ndjson" } }), 120);
  }
  if ((m = p.match(/\/service-envs\/([^/]+)\/metrics$/))) {
    const to = Number(u.searchParams.get("to") ?? Math.floor(Date.now() / 1000));
    const from = Number(u.searchParams.get("from") ?? to - 3600);
    const step = Number(u.searchParams.get("step") ?? Math.max(15, Math.floor((to - from) / 120)));
    return wait(json(metrics((u.searchParams.get("series") ?? "").split(",").filter(Boolean), from, to, step)));
  }
  return wait(problem(404, `mock: no route for ${method} ${p}`));
}

/** A running build emits its remaining lines over time (used by the live build-log stream in mock mode). */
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
