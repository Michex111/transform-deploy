import { seedAccount } from "./account-seed";
import type { CdnStore } from "@/lib/cdn";
import type { WebStore } from "./web-stats";
import { seedBlob, seedSandboxes } from "./blob-seed";
import type { FwStore } from "@/lib/firewall";
import type { AlertRule, Notebook } from "@/lib/observability";
import type { ApiEvent, AuditEntry, Build, DeployHook, Deployment, DeploymentTarget, DiskState, Domain, EnvState, Environment, GitHubInstallation, GitHubRepo, Member, MetricsResult, Me, Plan, Project, Role, ServiceEnv } from "../types";

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();

export const dep = (id: string, seId: string, buildId: string, status: Deployment["status"], sha: string, minAgo: number, secs: number, trigger: Deployment["trigger"] = "push", error?: string): Deployment => ({
  id, service_env_id: seId, build_id: buildId, trigger, status, sha, force: false, cancel_requested: false, push_id: trigger === "push" ? `push-${id}` : null,
  error: error ?? null, created_at: ago(minAgo), started_at: ago(minAgo),
  finished_at: status === "in_progress" || status === "pending" ? null : new Date(Date.now() - minAgo * 60_000 + secs * 1000).toISOString(),
});

const se = (id: string, service: string, type: "container" | "static", env: string, sha: string, depId: string | null, buildId: string | null, extra: Partial<ServiceEnv> = {}): ServiceEnv => ({
  id, service_id: `svc-${service}`, service_name: service, service_type: type, service_status: "active",
  environment_id: `env-${env}`, environment_name: env, env_version: 3, deployed_sha: sha, current_build_id: buildId,
  current_deployment_id: depId, host: "host-1", port: type === "container" ? 8000 : null, ...extra,
});

/** The whole fake backend state. Mutations change it; `resetMock()` restores the seed (tests call it). */
function seed() {
  const org = { id: "org-1", slug: "acme", name: "Acme", created_at: "2026-01-10T09:00:00Z" };
  const me: Me = {
    user: { id: "u-1", username: "ada", email: "ada@example.com", display_name: "Ada Lovelace" },
    // `localStorage.mock_role` lets you try the dashboard as a lower role (viewer, developer, admin).
    orgs: [{ org, role: ((typeof localStorage !== "undefined" && localStorage.getItem("mock_role")) || "owner") as Role }],
    auth_method: "session",
    is_platform_admin: false,
    csrf_token: "mock-csrf",
  };
  const projects: Project[] = [
    { id: "p-1", provider: "github", full_name: "acme/storefront", default_branch: "main", config_path: "transform.yaml", created_at: ago(60 * 24 * 40) },
    { id: "p-2", provider: "github", full_name: "acme/docs-site", default_branch: "main", config_path: "transform.yaml", created_at: ago(60 * 24 * 12) },
  ];
  const serviceEnvs: Record<string, ServiceEnv[]> = {
    "p-1": [
      se("se-1", "api", "container", "production", "86ea0e9c1f", "d-1", "b-1"),
      se("se-2", "web", "static", "production", "86ea0e9c1f", "d-5", "b-5"),
      se("se-3", "api", "container", "staging", "ac6e028b77", "d-7", "b-7", { sleeping: true, slept_at: ago(42) }),
    ],
    "p-2": [se("se-4", "site", "static", "production", "4f2a9d0e11", "d-9", "b-9")],
  };
  const deployments: Record<string, Deployment[]> = {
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
  const messages: Record<string, string> = {
    "d-0": "feat: stream order status over SSE",
    "d-1": "fix: round cart totals to cents",
    "d-2": "refactor: split orders service",
    "d-3": "feat: add product search endpoint",
    "d-5": "fix: round cart totals to cents",
    "d-6": "feat: add product search endpoint",
    "d-9": "docs: add self-hosting guide",
  };

  const members: Member[] = [
    { user_id: "u-1", username: "ada", email: "ada@example.com", display_name: "Ada Lovelace", role: "owner", joined_at: ago(60 * 24 * 90) },
    { user_id: "u-2", username: "grace", email: "grace@example.com", display_name: "Grace Hopper", role: "admin", joined_at: ago(60 * 24 * 60) },
    { user_id: "u-3", username: "alan", email: "alan@example.com", display_name: "Alan Turing", role: "developer", joined_at: ago(60 * 24 * 30) },
    { user_id: "u-4", username: "margaret", email: "margaret@example.com", display_name: "Margaret Hamilton", role: "viewer", joined_at: ago(60 * 24 * 9) },
  ];
  // People who have signed in once and can be added by email.
  const directory = [
    { user_id: "u-5", username: "linus", email: "linus@example.com", display_name: "Linus Torvalds" },
    { user_id: "u-6", username: "barbara", email: "barbara@example.com", display_name: "Barbara Liskov" },
  ];
  const installations: GitHubInstallation[] = [{ id: "inst-1", account_login: "acme", account_type: "Organization", state: "active", created_at: ago(60 * 24 * 80) }];
  const repos: GitHubRepo[] = [
    { repo_id: 101, full_name: "acme/storefront", default_branch: "main", private: true, archived: false, project_id: "p-1" },
    { repo_id: 102, full_name: "acme/docs-site", default_branch: "main", private: false, archived: false, project_id: "p-2" },
    { repo_id: 103, full_name: "acme/payments-service", default_branch: "main", private: true, archived: false },
    { repo_id: 104, full_name: "acme/mobile-app", default_branch: "develop", private: true, archived: false },
    { repo_id: 105, full_name: "acme/design-tokens", default_branch: "main", private: false, archived: false },
    { repo_id: 106, full_name: "acme/legacy-monolith", default_branch: "master", private: true, archived: true },
  ];
  const domains: Record<string, Domain[]> = {
    "se-1": [
      { id: "dom-1", hostname: "api.storefront.acme.app", kind: "platform", verified: true, url: "https://api.storefront.acme.app", created_at: ago(60 * 24 * 40) },
      { id: "dom-6", hostname: "api.acme.example", kind: "custom", verified: false, created_at: ago(60 * 3), dns: { txt_name: "_transform-challenge.api.acme.example", txt_value: "transform-verify=YXBpLmFjbWUuZXhh", cname_target: "edge.transform.example" } },
    ],
    "se-2": [
      { id: "dom-2", hostname: "storefront.acme.app", kind: "platform", verified: true, url: "https://storefront.acme.app", created_at: ago(60 * 24 * 40) },
      { id: "dom-3", hostname: "shop.acme.example", kind: "custom", verified: true, url: "https://shop.acme.example", created_at: ago(60 * 24 * 20) },
    ],
    "se-3": [{ id: "dom-4", hostname: "api-staging.storefront.acme.app", kind: "platform", verified: true, url: "https://api-staging.storefront.acme.app", created_at: ago(60 * 24 * 40) }],
    "se-4": [{ id: "dom-5", hostname: "docs.acme.dev", kind: "custom", verified: false, created_at: ago(60 * 24 * 2) }],
  };

  // The timeline, built from the deployments above plus a few of every other kind. Newest first; ids grow with time.
  const seToProject = (seId: string) => Object.entries(serviceEnvs).find(([, l]) => l.some((e) => e.id === seId))?.[0];
  const raw: Omit<ApiEvent, "id">[] = [];
  const add = (kind: ApiEvent["kind"], seId: string | null, minAgo: number, payload: Record<string, unknown> = {}, actor: ApiEvent["actor_kind"] = "system") =>
    raw.push({ kind, project_id: seId ? seToProject(seId) ?? null : null, service_env_id: seId, actor_kind: actor, actor_id: actor === "user" ? "u-1" : null, payload, created_at: ago(minAgo) });
  for (const [seId, list] of Object.entries(deployments)) {
    for (const d of list) {
      const p = { deployment_id: d.id, build_id: d.build_id, trigger: d.trigger, message: messages[d.id] ?? "" };
      const created = (Date.now() - Date.parse(d.created_at)) / 60_000;
      add("deploy.started", seId, created, p, d.trigger === "manual" ? "user" : "system");
      if (d.status === "succeeded") add("deploy.succeeded", seId, created - 0.7, p);
      else if (d.status === "failed") add("deploy.failed", seId, created - 0.4, { ...p, error: d.error });
      else if (d.status === "skipped") add("deploy.skipped", seId, created - 0.1, p);
    }
  }
  add("instance.crashed", "se-1", 60 * 7, { exit_code: 137, instance: 0 });
  add("instance.restarted", "se-1", 60 * 7 - 1, { instance: 0 });
  add("disk.nearly_full", "se-1", 60 * 30, { used_bytes: 840_000_000, size_bytes: 1_000_000_000 });
  add("settings.changed", "se-3", 60 * 24 * 2, { keys: ["health.timeout", "resources.memory"] }, "user");
  add("shell.opened", "se-1", 60 * 24 * 2 + 40, { instance: 0 }, "user");
  add("shell.closed", "se-1", 60 * 24 * 2 + 31, { seconds: 540 }, "user");
  add("service.suspended", "se-3", 60 * 24 * 4, {}, "user");
  add("service.resumed", "se-3", 60 * 24 * 4 - 90, {}, "user");
  add("org.plan_changed", null, 60 * 24 * 30, { from: "hobby", to: "team" });
  raw.sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at));
  const events: ApiEvent[] = raw.map((e, i) => ({ ...e, id: i + 1 })).reverse();

  const audit: AuditEntry[] = (
    [
      ["user", "u-1", "project.import", "project", "p-2", { repo: "acme/docs-site" }, 60 * 24 * 12],
      ["user", "u-1", "environment.create", "environment", "env-staging", { name: "staging", branch: "staging" }, 60 * 24 * 11],
      ["user", "u-1", "member.add", "user", "u-2", { role: "admin" }, 60 * 24 * 60],
      ["user", "u-2", "deploy_hook.create", "project", "p-1", { name: "ci" }, 60 * 24 * 21],
      ["user", "u-1", "member.update", "user", "u-3", { role: "developer", from: "viewer" }, 60 * 24 * 14],
      ["user", "u-1", "service_env.suspend", "service_env", "se-3", {}, 60 * 24 * 4],
      ["system", null, "project.deploy_by_hook", "project", "p-1", { hook: "ci" }, 60 * 26],
      ["api_key", null, "deployment.create", "deployment", "d-4", { trigger: "rollback" }, 60 * 50],
    ] as const
  ).map(([actor_kind, actor_user_id, action, target_kind, target_id, metadata, m], i) => ({ id: 100 - i, actor_kind, actor_user_id, action, target_kind, target_id, metadata: { ...metadata }, created_at: ago(m) })) as AuditEntry[];
  audit.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)); // newest first, as the API returns it
  audit.forEach((a, i) => (a.id = 100 - i));

  const limits = (o: Partial<Plan["limits"]>): Plan["limits"] => ({ max_services: 3, max_instances: 3, instance_types: ["nano"], shell: false, disk_max_gb: 1, log_retention_days: 3, metrics_retention_days: 3, concurrent_builds: 1, builds_per_day: 20, max_domains: 3, edge_requests_per_sec: 20, event_retention_days: 7, ...o });
  const plans: Plan[] = [
    { id: "hobby", name: "Hobby", rank: 1, limits: limits({}) },
    { id: "team", name: "Pro", rank: 2, limits: limits({ max_services: 25, max_instances: 25, instance_types: ["nano", "small", "medium"], shell: true, disk_max_gb: 20, log_retention_days: 14, metrics_retention_days: 30, concurrent_builds: 3, builds_per_day: 200, max_domains: 25, edge_requests_per_sec: 200, event_retention_days: 30 }) },
    { id: "scale", name: "Scale", rank: 3, limits: limits({ max_services: 200, max_instances: 200, instance_types: ["nano", "small", "medium", "large"], shell: true, disk_max_gb: 200, log_retention_days: 30, metrics_retention_days: 90, concurrent_builds: 10, builds_per_day: 2000, max_domains: 200, edge_requests_per_sec: 2000, event_retention_days: 90 }) },
  ];
  const instanceTypes = [
    { id: "nano", name: "Nano", cpu: 0.25, memory_bytes: 256 * 2 ** 20 },
    { id: "small", name: "Small", cpu: 0.5, memory_bytes: 512 * 2 ** 20 },
    { id: "medium", name: "Medium", cpu: 1, memory_bytes: 2 ** 30 },
    { id: "large", name: "Large", cpu: 2, memory_bytes: 4 * 2 ** 30 },
  ];
  const envVar = (key: string, secret: boolean, value: string | null, minAgo: number) => ({ key, secret, value, updated_at: ago(minAgo), updated_by: "Ada Lovelace" });
  const sharedEnv = [{ key: "SENTRY_DSN", secret: false, value: "https://public@sentry.example/1", projects: ["p-1"], updated_at: ago(60 * 24 * 7), updated_by: "Grace Hopper" }];
  // What secrets were set to, so that environments can be compared as the server does it.
  const secretValues: Record<string, string> = { "se-1:DATABASE_URL": "postgres://prod", "se-3:DATABASE_URL": "postgres://prod", "se-1:STRIPE_SECRET_KEY": "sk-live" };
  const env: Record<string, EnvState> = {
    "se-1": { version: 4, deployed_version: 4, vars: [envVar("DATABASE_URL", true, null, 60 * 24 * 30), envVar("STRIPE_SECRET_KEY", true, null, 60 * 24 * 12), envVar("LOG_LEVEL", false, "info", 60 * 24 * 3), envVar("PORT", false, "8000", 60 * 24 * 40)] },
    "se-2": { version: 1, deployed_version: 1, vars: [envVar("PUBLIC_API_URL", false, "https://api.storefront.acme.app", 60 * 24 * 40)] },
    "se-3": { version: 2, deployed_version: 1, vars: [envVar("DATABASE_URL", true, null, 60 * 24 * 5), envVar("LOG_LEVEL", false, "debug", 60 * 24 * 2)] },
    "se-4": { version: 0, deployed_version: 0, vars: [] },
  };
  const environments: Record<string, Environment[]> = {
    "p-1": [{ id: "env-production", name: "production", branch: "main", auto_deploy: true }, { id: "env-staging", name: "staging", branch: "staging", auto_deploy: true }],
    "p-2": [{ id: "env-production", name: "production", branch: "main", auto_deploy: true }],
  };
  const hooks: Record<string, DeployHook[]> = {
    "p-1": [{ id: "hook-1", name: "ci", environment: "production", hint: "…a1b2", created_at: ago(60 * 24 * 21), last_used_at: ago(60 * 26) }],
  };
  // Disks by service env. The production API has a 5 GiB disk that is nearly full; staging's was detached and is waiting for deletion.
  const GiB = 2 ** 30;
  const disks: Record<string, DiskState> = {
    "se-1": { attached: true, origin: "transform.yaml", mount_path: "/data", size_bytes: 5 * GiB, used_bytes: Math.round(4.3 * GiB), used_at: ago(1), host: "host-1", status: "active", delete_after: null, warning: "nearly_full", driver: "local", limit: "soft" },
    "se-3": { attached: false, origin: null, mount_path: "/data", size_bytes: 1 * GiB, used_bytes: Math.round(0.2 * GiB), used_at: ago(60 * 24), host: "host-2", status: "removing", delete_after: new Date(Date.now() + 5 * 86400_000).toISOString(), warning: null, driver: "local", limit: "soft" },
  };
  // transform.yaml overrides set from the dashboard, by service env (staging runs a bigger instance than its file says).
  const settingOverrides: Record<string, Record<string, string>> = { "se-3": { "run.instance_type": "small" } };
  // Observability: saved queries and alert rules (see ./observability.ts).
  const notebooks: Notebook[] = [
    { id: "nb-1", name: "Checkout latency", created_by: "Ada Lovelace", created_at: ago(60 * 24 * 6), updated_at: ago(60 * 24 * 2), cells: [{ id: "c-1", title: "Slowest routes (p95)", query: { metric: "latency", agg: "p95", by: ["route"], filter: [] } }] },
  ];
  const alerts: AlertRule[] = [
    { id: "al-1", name: "High 5xx count", query: { metric: "errors", agg: "sum", by: [], filter: [], service_env: "se-1" }, window_min: 15, op: "gt", threshold: 100000, enabled: true, state: "ok", value: 0, created_at: ago(60 * 24 * 9) },
  ];
  const blob = seedBlob(env, serviceEnvs, ago);
  const sandbox = seedSandboxes(ago, (m) => new Date(Date.now() + m * 60_000).toISOString());
  /** How long each wake took (ms) and when, per service environment: what the wake-time numbers are made of. */
  const wakes: Record<string, { at: string; ms: number }[]> = {
    "se-1": [{ at: ago(60 * 20), ms: 38 }, { at: ago(60 * 9), ms: 52 }, { at: ago(60 * 3), ms: 41 }],
    "se-3": [{ at: ago(60 * 14), ms: 44 }, { at: ago(60 * 2), ms: 36 }],
  };
  const account = seedAccount(ago, (m) => new Date(Date.now() + m * 60_000).toISOString());
  const security = {
    verified: false,
    revokedAt: null as string | null,
    tokens: [
      { id: "tok-1", name: "ci", owner: "Ada Lovelace", hint: "a1b2", scoped: true, created_at: ago(60 * 24 * 20), last_used_at: ago(30), expires_at: null },
      { id: "tok-2", name: "laptop", owner: "Grace Hopper", hint: "9f3c", scoped: false, created_at: ago(60 * 24 * 40), last_used_at: null, expires_at: null },
    ],
  };
  const logDrains: import("../types").LogDrain[] = [];
  return { releases: [] as import("./pipeline").MockRelease[], security, logDrains, protectionExtra: {} as Record<string, { trusted_ips: string[]; bypass: boolean }>, sharedEnv, secretValues, account, wakes, blob, sandbox, firewall: {} as Record<string, FwStore>, cdn: {} as Record<string, CdnStore>, web: {} as Record<string, WebStore>, notebooks, alerts, nextObsId: 100, org, me, projects, disks, settingOverrides, serviceEnvs, deployments, env, environments, hooks, domainChecks: {} as Record<string, number>, messages, members, directory, installations, repos, domains, events, audit, plans, instanceTypes, planId: "team", nextEventId: events.length + 1, nextAuditId: 101 };
}

export type Db = ReturnType<typeof seed>;
export let db: Db = seed();
export const resetMock = () => {
  db = seed();
};

export const allDeployments = () => Object.values(db.deployments).flat();
/** Why a push produced this deployment: the files that matched the service's watch patterns. */
const decisionsFor = (d: Deployment) => {
  const env = Object.values(db.serviceEnvs).flat().find((e) => (db.deployments[e.id] ?? []).includes(d));
  return env ? [{ service: env.service_name, environment: env.environment_name, outcome: "build" as const, reason: "Files this service watches changed", build_id: d.build_id, base_sha: "0".repeat(10), matched_files: { "src/**": ["src/orders/handler.ts", "src/orders/totals.ts"], "package.json": ["package.json"] } }] : [];
};
export const pushesFor = (projectId: string) =>
  (db.serviceEnvs[projectId] ?? []).flatMap((e) => db.deployments[e.id] ?? []).filter((d) => d.push_id).map((d, i) => ({
    id: d.push_id!, seq: i + 1, ref: "refs/heads/main", before_sha: "0".repeat(10), after_sha: d.sha, pusher: "ada",
    message: db.messages[d.id] ?? "chore: update dependencies", status: "resolved", source: "webhook", received_at: d.created_at, decisions: decisionsFor(d),
  }));

export const buildOf = (d: Deployment): Build => ({
  id: d.build_id, service_id: "svc", status: d.status === "in_progress" ? "running" : d.status === "failed" ? "failed" : d.status === "skipped" ? "canceled" : "succeeded",
  sha: d.sha, content_key: "ck-" + d.sha, image: d.status === "succeeded" ? `registry.local/acme/api@sha256:${d.sha.padEnd(12, "0")}` : null, image_digest: d.status === "succeeded" ? `sha256:${d.sha.padEnd(16, "0")}` : null,
  image_size: 84_000_000, attempts: 1, cancel_requested: false, log_bytes: 4200, log_truncated: false,
  failure: d.status === "failed" ? "build" : null, error: d.error, created_at: d.created_at, started_at: d.started_at, finished_at: d.finished_at,
});

/** Build log text for a build, `upTo` lines of it (a running build shows only the first few). */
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
const WARNS = ["WARN slow query on orders (412ms)", "WARN retrying payment provider (attempt 2)"];
const GRID = 2300;
/** The line the service "wrote" at grid slot k: the same slot always gives the same line, so paging and following agree. */
function logLine(k: number, instances: number) {
  const at = k * GRID;
  const r = REQS[(k * 7) % REQS.length]!;
  const bad = r.includes(" 502 ");
  const warn = !bad && k % 11 === 0;
  const data = bad ? `ERROR upstream payment provider timed out after 1000ms (${r})` : warn ? WARNS[k % WARNS.length]! : r;
  return { id: at, ts: new Date(at).toISOString(), stream: bad ? "stderr" : "stdout", instance: k % Math.max(1, instances), data: data + "\n" };
}

export interface MockLogFilter { q?: string | null; stream?: string | null; instance?: number | null }
const keep = (l: ReturnType<typeof logLine>, f: MockLogFilter) =>
  (!f.q || l.data.toLowerCase().includes(f.q.toLowerCase())) && (!f.stream || l.stream === f.stream) && (f.instance == null || l.instance === f.instance);

/** The newest `max` matching lines in (sinceMs, untilMs), oldest first. */
export function runtimeLinesBetween(sinceMs: number, untilMs: number, max: number, instances: number, f: MockLogFilter = {}) {
  const out: ReturnType<typeof logLine>[] = [];
  for (let k = Math.floor((untilMs - 1) / GRID), n = 0; k * GRID >= sinceMs && out.length < max && n < 40_000; k--, n++) {
    const l = logLine(k, instances);
    if (keep(l, f)) out.push(l);
  }
  return out.reverse();
}
/** The line written at the next grid slot after `afterMs`, if it is due by `nowMs` (what following a live service yields). */
export function nextRuntimeLine(afterMs: number, nowMs: number, instances: number, f: MockLogFilter = {}) {
  for (let k = Math.floor(afterMs / GRID) + 1; k * GRID <= nowMs; k++) {
    const l = logLine(k, instances);
    if (keep(l, f)) return l;
  }
  return undefined;
}
export const runtimeLines = (now: number, n: number) => runtimeLinesBetween(0, now + 1, n, 1);

export function metrics(names: string[], from: number, to: number, step: number, instance?: number): MetricsResult {
  const defs: Record<string, [string, (x: number) => number]> = {
    cpu: ["percent", (x) => 18 + 12 * Math.sin(x / 9) + 6 * Math.sin(x / 2.3)],
    memory: ["bytes", (x) => 210e6 + 30e6 * Math.sin(x / 15) + x * 0.2e6],
    memory_limit: ["bytes", () => 512 * 2 ** 20],
    requests: ["per_second", (x) => 40 + 22 * Math.sin(x / 7) + 8 * Math.sin(x / 1.7)],
    status_2xx: ["per_second", (x) => 36 + 20 * Math.sin(x / 7)],
    status_3xx: ["per_second", (x) => Math.max(0, 1.2 + 0.8 * Math.sin(x / 4))],
    restarts: ["count", (x) => (x > 40 ? 1 : 0)],
    status_4xx: ["per_second", (x) => Math.max(0, 2 + 1.5 * Math.sin(x / 5))],
    status_5xx: ["per_second", (x) => (Math.sin(x / 11) > 0.92 ? 3 : 0)],
    latency_p50: ["seconds", (x) => 0.018 + 0.006 * Math.sin(x / 8)],
    latency_p95: ["seconds", (x) => 0.09 + 0.04 * Math.sin(x / 6)],
    latency_p99: ["seconds", (x) => 0.22 + 0.1 * Math.sin(x / 5)],
    wake_p50: ["seconds", (x) => 0.038 + 0.008 * Math.sin(x / 7)],
    wake_p95: ["seconds", (x) => 0.071 + 0.016 * Math.sin(x / 5)],
    wakes: ["count", (x) => (Math.sin(x / 3) > 0.55 ? 1 : 0)],
    network_rx: ["bytes_per_second", (x) => 120e3 + 60e3 * Math.sin(x / 6)],
    network_tx: ["bytes_per_second", (x) => 480e3 + 160e3 * Math.sin(x / 6)],
  };
  const series = names.filter((n) => n in defs).map((n) => {
    const [unit, f] = defs[n]!;
    const points: (number | null)[][] = [];
    // One instance's share of the sum: the first takes a little more (it is the one that restarted).
    const share = instance === undefined || n === "memory_limit" || n.startsWith("latency") ? 1 : instance === 0 ? 0.6 : 0.4;
    for (let t = from, i = 0; t < to; t += step, i++) points.push([t, Math.max(0, f(i) * share)]);
    return { name: n as MetricsResult["series"][number]["name"], unit, points };
  });
  return { from, to, step_seconds: step, resolution_seconds: 60, series };
}

/** Dev-only: act as another role in the mock org (the account menu's "Mock role"). */
export function setMockRole(role: Role) {
  localStorage.setItem("mock_role", role);
  db.me.orgs[0]!.role = role;
}
export const getMockRole = (): Role => db.me.orgs[0]!.role;

/** Where a deployment ran: one row per instance of its service (a static site has none). */
export function targetsOf(d: Deployment): DeploymentTarget[] {
  const env = Object.values(db.serviceEnvs).flat().find((e) => (db.deployments[e.id] ?? []).includes(d));
  if (!env || env.service_type === "static" || d.status === "pending" || d.status === "skipped" || (d.status === "in_progress" && d.trigger !== "manual")) return []; // a push is still building
  const n = env.id === "se-1" ? 2 : 1;
  const status = { succeeded: "running", in_progress: "starting", failed: "failed", superseded: "stopped", canceled: "stopped" }[d.status];
  return Array.from({ length: n }, (_, i) => ({
    instance: i, kept: d.id === "d-1" && i === 1, host_id: `h-${i + 1}`, host_name: `host-${i + 1}`, status: status ?? "unknown", port: d.status === "failed" ? null : 8000 + i,
    error_code: d.status === "failed" ? "health_check_failed" : null,
    detail: d.status === "failed" ? "The container did not answer /healthz within 30s" : null,
    log_tail: d.status === "failed" ? "Error: listen EADDRINUSE: address already in use :::8000\n    at Server.setupListenHandle [as _listen2] (node:net:1817:16)\n    at listenInCluster (node:net:1865:12)" : null,
    finished_at: d.finished_at ?? null,
  }));
}
