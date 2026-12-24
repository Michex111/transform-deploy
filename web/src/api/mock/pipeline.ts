/**
 * What happens after "Deploy", the way the control plane does it: the push is checked, each service that changed gets a
 * build, and only a finished build becomes a deployment. State follows from the clock, so every read is up to date.
 */
import type { ApiEvent, Build, Deployment, Push, ServiceEnv } from "../types";
import { allDeployments, buildOf, db, dep, pushesFor } from "./data";

/** How long each step takes, in ms (tests make them short). */
export const STEP = { check: 900, queue: 900, build: 9_000, deploy: 4_000 };

export interface MockReleaseItem { se: string; build_id: string; outcome: "build" | "skip"; reason: string; fails?: boolean; canceled?: number; deployment?: string; live?: boolean }
export interface MockRelease { push_id: string; project: string; environment: string; branch: string; sha: string; message: string; at: number; items: MockReleaseItem[] }

const envOf = (id: string): ServiceEnv | undefined => Object.values(db.serviceEnvs).flat().find((e) => e.id === id);

/** Who follows the timeline (org.ts); a release tells them when it starts and when it is live. */
export const eventListeners = new Set<(e: ApiEvent) => void>();
function emit(kind: ApiEvent["kind"], r: MockRelease, it: MockReleaseItem) {
  const e: ApiEvent = { id: db.nextEventId++, kind, project_id: r.project, service_env_id: it.se, actor_kind: "system", actor_id: null, payload: { deployment_id: it.deployment, build_id: it.build_id, trigger: "push", message: r.message }, created_at: new Date().toISOString() };
  db.events.unshift(e);
  eventListeners.forEach((f) => f(e));
}

export function startRelease(project: string, environment: string, envs: ServiceEnv[], opts: { sha?: string; force?: boolean; fails?: boolean }): MockRelease {
  const n = db.releases.length + 1;
  const sha = opts.sha ?? `f3a91c7d${String(20 + n)}`;
  const r: MockRelease = {
    push_id: `push-manual-${n}`, project, environment, sha, at: Date.now(), message: "feat: faster checkout page",
    branch: db.environments[project]?.find((e) => e.name === environment)?.branch ?? "main",
    items: envs.map((e, i) => {
      const same = !opts.force && e.deployed_sha === sha;
      return { se: e.id, build_id: `b-manual-${n}-${i}`, outcome: same ? "skip" : "build", reason: same ? "Nothing this service watches changed since the release it runs" : "Files this service watches changed", fails: opts.fails };
    }),
  };
  db.releases.unshift(r);
  return r;
}

type Phase = "checking" | "queued" | "running" | "built" | "canceled";
function phase(r: MockRelease, it: MockReleaseItem, now = Date.now()): Phase {
  const t = now - r.at;
  if (it.canceled) return "canceled";
  if (t < STEP.check) return "checking";
  if (t < STEP.check + STEP.queue) return "queued";
  if (t < STEP.check + STEP.queue + STEP.build) return "running";
  return "built";
}

/** Move every release on to where the clock says it is. */
export function advance(now = Date.now()) {
  for (const r of db.releases) for (const it of r.items) {
    if (it.outcome !== "build" || it.fails || phase(r, it, now) !== "built") continue;
    const se = envOf(it.se);
    if (!se) continue;
    if (!it.deployment) {
      it.deployment = `d-${r.push_id.slice(5)}-${it.se}`;
      const d: Deployment = { ...dep(it.deployment, se.id, it.build_id, "in_progress", r.sha, 0, 0, "push"), push_id: r.push_id };
      (db.deployments[se.id] ??= []).unshift(d);
      db.messages[d.id] = r.message;
      emit("deploy.started", r, it);
    }
    const d = db.deployments[se.id]!.find((x) => x.id === it.deployment);
    if (!it.live && d?.status === "in_progress" && now - r.at >= STEP.check + STEP.queue + STEP.build + STEP.deploy) {
      it.live = true;
      d.status = "succeeded";
      d.finished_at = new Date(now).toISOString();
      Object.assign(se, { current_deployment_id: d.id, current_build_id: d.build_id, deployed_sha: r.sha });
      emit("deploy.succeeded", r, it);
    }
  }
}

function releaseBuild(r: MockRelease, it: MockReleaseItem): Build | undefined {
  if (it.outcome !== "build") return undefined;
  const p = phase(r, it);
  if (p === "checking") return undefined;
  const iso = (ms: number) => new Date(ms).toISOString();
  const queued = r.at + STEP.check, started = queued + STEP.queue, done = started + STEP.build;
  const status = p === "queued" ? "queued" : p === "running" ? "running" : p === "canceled" ? "canceled" : it.fails ? "failed" : "succeeded";
  return {
    ...buildOf(dep("x", it.se, it.build_id, status === "succeeded" ? "succeeded" : status === "failed" ? "failed" : "in_progress", r.sha, 0, 0)),
    id: it.build_id, service_id: envOf(it.se)?.service_id ?? "svc", status, error: status === "failed" ? "build failed: exit code 2" : null, failure: status === "failed" ? "build" : null,
    created_at: iso(queued), started_at: p === "queued" ? null : iso(started), finished_at: p === "canceled" ? iso(it.canceled!) : p === "built" ? iso(done) : null,
  };
}

export function findBuild(id: string): { build: Build; item?: MockReleaseItem } | undefined {
  advance();
  for (const r of db.releases) for (const it of r.items) if (it.build_id === id) { const build = releaseBuild(r, it); return build && { build, item: it }; }
  const d = allDeployments().find((x) => x.build_id === id);
  return d && { build: buildOf(d) };
}

export function buildsOfService(serviceId: string): Build[] {
  advance();
  const own = db.releases.flatMap((r) => r.items.filter((it) => envOf(it.se)?.service_id === serviceId).map((it) => releaseBuild(r, it))).filter((b): b is Build => !!b);
  const known = new Set(own.map((b) => b.id));
  const rest = Object.values(db.serviceEnvs).flat().filter((e) => e.service_id === serviceId).flatMap((e) => db.deployments[e.id] ?? []).map((d) => ({ ...buildOf(d), service_id: serviceId })).filter((b) => !known.has(b.id));
  return [...own, ...rest].sort((a, b) => b.created_at.localeCompare(a.created_at));
}

/** The project's pushes: the ones still on their way (or that built nothing) first, then those behind its deployments. */
export function pushes(project: string): Push[] {
  advance();
  const own: Push[] = db.releases.filter((r) => r.project === project).map((r, i) => {
    const checking = Date.now() - r.at < STEP.check;
    return {
      id: r.push_id, seq: 1000 - i, ref: `refs/heads/${r.branch}`, before_sha: "0".repeat(10), after_sha: r.sha, pusher: "ada", message: r.message,
      status: checking ? "resolving" : "resolved", source: "manual", received_at: new Date(r.at).toISOString(),
      decisions: checking ? [] : r.items.map((it) => ({ service: envOf(it.se)?.service_name ?? "", environment: r.environment, outcome: it.outcome, reason: it.reason, build_id: it.outcome === "build" ? it.build_id : null, base_sha: null })),
    };
  });
  const known = new Set(own.map((p) => p.id));
  return [...own, ...(pushesFor(project) as Push[]).filter((p) => !known.has(p.id))];
}
