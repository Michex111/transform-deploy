/** The service console: redeploy and rollback, instances, settings. */
import type { ServiceEnv } from "../types";
import { allDeployments, buildOf, db, dep } from "./data";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { findBuild } from "./pipeline";
import { json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}/service-envs/{id}";
const envOf = (id: string) => Object.values(db.serviceEnvs).flat().find((e) => e.id === id);

route("POST", `${O}/deployments`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  const list = (db.deployments[se.id] ??= []);
  const n = allDeployments().length + 1;
  const buildId = (body as { build_id?: string } | undefined)?.build_id;

  if (buildId) {
    const target = list.find((d) => d.build_id === buildId);
    if (!target) return problem(404, "Build not found", "This service has no such build.");
    if (target.status !== "succeeded" && target.status !== "superseded") return problem(422, "Build can't be deployed", "Only a build that finished successfully can be deployed.");
    if (target.id === se.current_deployment_id) return problem(409, "Already live", "This build is already the one running.");
    // A rollback is instant: nothing is built, the earlier release just starts serving again.
    const before = list.find((d) => d.id === se.current_deployment_id);
    if (before) before.status = "superseded";
    const d = dep(`d-${n}`, se.id, buildId, "succeeded", target.sha, 0, 3, "rollback");
    list.unshift(d);
    se.current_deployment_id = d.id;
    se.current_build_id = buildId;
    se.deployed_sha = target.sha;
    audit("deployment.create", "deployment", d.id, { trigger: "rollback", build_id: buildId });
    return json(d, 202);
  }

  if (!se.current_build_id) return problem(409, "Nothing is running", "There is no release to redeploy yet.");
  const d = dep(`d-${n}`, se.id, se.current_build_id, "in_progress", se.deployed_sha ?? "0000000", 0, 0, "manual");
  list.unshift(d);
  const env = db.env[se.id];
  if (env) env.deployed_version = env.version; // the redeploy starts with the current variables
  audit("deployment.create", "deployment", d.id, { trigger: "manual" });
  return json(d, 202);
});

route("GET", `${O}/instances`, ({ p }) => {
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  if (se.service_type === "static") return json({ instance_type: null, cpu: null, memory_bytes: null, deployed: 0, desired: 0, deployment_id: null, instances: [] });
  const count = Number(settingsOf(se).settings.find((x) => x.key === "run.instances")?.value ?? 1);
  const asleep = !!se.sleeping;
  return json({
    sleep: sleepState(se),
    instance_type: settingsOf(se).settings.find((x) => x.key === "run.instance_type")?.value ?? "small", cpu: 0.5, memory_bytes: 512 * 2 ** 20, deployed: count, desired: count, deployment_id: null,
    instances: Array.from({ length: count }, (_, i) => ({
      instance: i, app: `s-${se.id}${i ? `-${i}` : ""}`, host: `host-${i + 1}`, host_id: `h-${i + 1}`, port: asleep ? null : 8000 + i, state: asleep ? "sleeping" : "running", draining: false,
      running_since: asleep ? null : new Date(Date.now() - (95 + i) * 60_000).toISOString(), restarts: i === 0 && se.id === "se-1" ? 1 : 0, cpu_pct: asleep ? null : 18 + i * 7, memory_bytes: asleep ? null : (210 + i * 40) * 2 ** 20,
    })),
  });
});

type Setting = { key: string; kind: "string" | "int" | "number" | "bool"; doc: string; value: string; from: "override" | "transform.yaml" | "default"; file?: string };

/** What transform.yaml and the defaults say, before any override. */
function baseSettings(se: { id: string; service_type: string }): Setting[] {
  if (se.service_type === "static") return [{ key: "static.dir", kind: "string", doc: "Directory of the build output to serve", value: "dist", from: "transform.yaml" }];
  const yaml = se.id === "se-1";
  return [
    { key: "run.instances", kind: "int", doc: "How many copies of the service run (1 to 100, within the plan)", value: yaml ? "2" : "1", from: yaml ? "transform.yaml" : "default" },
    { key: "run.instance_type", kind: "string", doc: "The size of each instance", value: se.id === "se-3" ? "nano" : "small", from: "transform.yaml" },
    { key: "run.port", kind: "int", doc: "The port the process listens on", value: "8000", from: "transform.yaml" },
    { key: "run.command", kind: "string", doc: "The command that starts the process; empty runs the image's own", value: "", from: "default" },
    { key: "run.sleep.enabled", kind: "bool", doc: "Sleep when no request has come for a while, and wake on the next one. A plan without always-on cannot turn this off.", value: "true", from: "default" },
    { key: "run.sleep.after", kind: "int", doc: "Minutes without a request before the service sleeps: 5, 10, 15, 30 or 60, within the plan", value: "15", from: "default" },
    { key: "health.timeout", kind: "int", doc: "Seconds a new instance has to answer its health check", value: "30", from: "default" },
  ];
}
export const SLEEP_AFTER = [5, 10, 15, 30, 60];
/** How the service sleeps now: what the plan allows decides, whatever the settings say. */
export function sleepConfig(se: { id: string; service_type: string }) {
  const s = settingsOf(se).settings;
  const lim = limitsNow();
  const enabled = lim.always_on ? s.find((x) => x.key === "run.sleep.enabled")?.value !== "false" : true;
  const after = Math.min(Number(s.find((x) => x.key === "run.sleep.after")?.value ?? 15), lim.sleep_after_max_min);
  return { enabled, after_min: after };
}
const median = (v: number[]) => (v.length ? [...v].sort((a, b) => a - b)[Math.floor((v.length - 1) / 2)]! : null);
export function sleepState(se: ServiceEnv) {
  const recent = (db.wakes[se.id] ?? []).filter((w) => Date.parse(w.at) > Date.now() - 86_400_000);
  return { ...sleepConfig(se), sleeping: !!se.sleeping, slept_at: se.sleeping ? se.slept_at ?? null : null, wake_p50_ms: median(recent.map((w) => w.ms)), wakes_24h: recent.length };
}
export function settingsOf(se: { id: string; service_type: string }) {
  const ov = db.settingOverrides[se.id] ?? {};
  const settings = baseSettings(se).map((b): Setting => (b.key in ov ? { ...b, value: ov[b.key]!, from: "override", file: b.from === "transform.yaml" ? b.value : undefined } : { ...b, file: b.from === "transform.yaml" ? b.value : undefined }));
  return { service_env_id: se.id, version: Object.keys(ov).length, settings, overrides: { ...ov } };
}

route("GET", `${O}/settings`, ({ p }) => {
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  return json(settingsOf(se));
});

route("PATCH", `${O}/settings`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  const { set = {}, unset = [] } = (body ?? {}) as { set?: Record<string, string>; unset?: string[] };
  const base = baseSettings(se);
  const plan = db.plans.find((x) => x.id === db.planId)!;
  for (const [k, v] of Object.entries(set)) {
    const def = base.find((b) => b.key === k);
    if (!def) return problem(422, "Unknown setting", `${k} is not a setting of this service.`);
    if (def.kind === "int" && !/^\d+$/.test(v) && !(k === "run.command")) return problem(422, "Invalid value", `${k} must be a whole number.`);
    if (k === "run.instances" && (Number(v) < 1 || Number(v) > 100)) return problem(422, "Invalid value", "run.instances is 1 to 100.");
    if (k === "run.instances" && Number(v) > plan.limits.max_instances) return problem(402, "Plan limit reached", `Your plan allows ${plan.limits.max_instances} instances.`);
    if (k === "run.sleep.enabled" && v !== "true" && v !== "false") return problem(422, "Invalid value", "run.sleep.enabled is true or false.");
    if (k === "run.sleep.enabled" && v === "false" && !limitsNow().always_on) return problem(402, "Not in this plan", "Always-on is part of Pro. Your plan's services sleep when idle.");
    if (k === "run.sleep.after" && !SLEEP_AFTER.includes(Number(v))) return problem(422, "Invalid value", `run.sleep.after is one of ${SLEEP_AFTER.join(", ")} minutes.`);
    if (k === "run.sleep.after" && Number(v) > limitsNow().sleep_after_max_min) return problem(402, "Plan limit reached", `Your plan allows sleeping after at most ${limitsNow().sleep_after_max_min} minutes.`);
    if (k === "run.instance_type" && !plan.limits.instance_types.includes(v)) return problem(402, "Not in this plan", `Your plan's instance types are ${plan.limits.instance_types.join(", ")}.`);
  }
  const ov = (db.settingOverrides[se.id] ??= {});
  for (const k of unset) delete ov[k];
  for (const [k, v] of Object.entries(set)) ov[k] = v;
  audit("settings.changed", "service_env", se.id, { keys: [...Object.keys(set), ...unset] });
  let push: string | null = null;
  if (se.sleeping && !sleepConfig(se).enabled) { se.sleeping = false; se.slept_at = null; } // always-on: it wakes now and stays up
  const sleepOnly = [...Object.keys(set), ...unset].every((k) => k.startsWith("run.sleep."));
  if (se.current_deployment_id && !sleepOnly) { // sleep settings are read by the edge, so they need no deployment
    const n = allDeployments().length + 1;
    const d = dep(`d-${n}`, se.id, se.current_build_id ?? `b-${n}`, "in_progress", se.deployed_sha ?? "0000000", 0, 0, "env_change");
    (db.deployments[se.id] ??= []).unshift(d);
    push = `push-settings-${n}`;
  }
  return json({ settings: settingsOf(se), push_id: push });
});

/** Start a sleeping service now rather than on its next request. */
route("POST", `${O}/wake`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  if (se.deleted || se.suspended) return problem(409, "Can't wake it", se.deleted ? "This service is deleted. Restore it first." : "This service is suspended. Resume it instead.");
  if (!se.sleeping) return problem(409, "Already awake", "This service is not asleep.");
  const list = (db.wakes[se.id] ??= []);
  const ms = 34 + ((list.length * 11) % 41);
  se.sleeping = false;
  se.slept_at = null;
  list.push({ at: new Date().toISOString(), ms });
  audit("service.woke", "service_env", se.id, { ms });
  return json({ woke_in_ms: ms });
});

// -- suspend, resume, delete, restore ---------------------------------------------------------------------------------
const flag = (path: "suspend" | "resume" | "restore", min: "developer" | "admin", apply: (se: ServiceEnv) => Response | void, kind: string) =>
  route("POST", `${O}/${path}`, ({ p }) => {
    const deny = needs(min);
    if (deny) return deny;
    const se = envOf(p[1]!);
    if (!se) return problem(404, "Service not found");
    const bad = apply(se);
    if (bad) return bad;
    audit(kind, "service_env", se.id, {});
    return json(se);
  });
flag("suspend", "developer", (se) => (se.deleted ? problem(409, "Service is deleted", "Restore it first.") : se.suspended ? problem(409, "Already suspended", "This service is already stopped.") : void (se.sleeping = false, se.slept_at = null, se.suspended = true)), "service.suspended");
flag("resume", "developer", (se) => (se.suspended ? void (se.suspended = false) : problem(409, "Not suspended", "This service is running.")), "service.resumed");
flag("restore", "admin", (se) => (se.deleted ? void (se.deleted = false) : problem(409, "Not deleted", "This service was not deleted.")), "service.restored");
route("DELETE", `${O}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  if (se.deleted) return problem(409, "Already deleted", "This service is already deleted.");
  se.deleted = true;
  se.suspended = false;
  audit("service.deleted", "service_env", se.id, {});
  return json(se);
});

route("POST", "/api/v1/orgs/{org}/deployments/{id}/cancel", ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const d = allDeployments().find((x) => x.id === p[1]);
  if (!d) return problem(404, "Deployment not found");
  if (d.status !== "pending" && d.status !== "in_progress") return problem(409, "Already finished", "This deployment has already finished, so there is nothing to cancel.");
  d.status = "canceled";
  d.cancel_requested = true;
  d.finished_at = new Date().toISOString();
  audit("deployment.cancel", "deployment", d.id);
  return json(d);
});

route("POST", "/api/v1/orgs/{org}/builds/{id}/cancel", ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const pending = findBuild(p[1]!);
  if (pending?.item && !pending.item.deployment && (pending.build.status === "queued" || pending.build.status === "running")) {
    pending.item.canceled = Date.now();
    audit("build.cancel", "build", p[1]!);
    return json(findBuild(p[1]!)!.build);
  }
  const d = allDeployments().find((x) => x.build_id === p[1]);
  if (!d) return problem(404, "Build not found");
  if (d.status !== "pending" && d.status !== "in_progress") return problem(409, "Already finished", "This build has already finished, so there is nothing to stop.");
  d.status = "canceled";
  d.finished_at = new Date().toISOString();
  audit("build.cancel", "build", d.build_id);
  return json({ ...buildOf(d), status: "canceled", cancel_requested: true });
});

route("GET", `${O}/disk`, ({ p }) => {
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  return json(db.disks[se.id] ?? { attached: false, driver: "local", limit: "soft" });
});

route("DELETE", `${O}/disk`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  const d = db.disks[se.id];
  if (!d?.status) return problem(404, "No disk", "This service never had a disk.");
  if (d.attached) return problem(409, "The service still has a disk", "Detach it first (remove run.disk from transform.yaml or the settings), then delete its data.");
  if (d.status === "removed") return problem(409, "Already deleted", "The data of this disk is gone.");
  d.status = "removed";
  d.used_bytes = 0;
  d.delete_after = null;
  audit("disk.removed", "service_env", se.id, {});
  return json(d);
});

route("POST", `${O}/shell-tickets`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  const plan = db.plans.find((x) => x.id === db.planId)!;
  if (!plan.limits.shell) return problem(403, "Shells are not part of this plan", "Upgrade the plan to open a shell in a running instance.");
  if (se.service_type === "static") return problem(422, "Nothing to open", "A static site has no instances.");
  const instance = (body as { instance?: number } | undefined)?.instance ?? 0;
  const count = se.id === "se-1" ? 2 : 1;
  if (instance >= count) return problem(404, "No such instance", `This service runs ${count} instance${count === 1 ? "" : "s"}.`);
  audit("shell.opened", "service_env", se.id, { instance });
  return json({ ticket: `tk_${Math.random().toString(36).slice(2, 14)}`, expires_at: new Date(Date.now() + 30_000).toISOString(), instance, path: `/api/v1/orgs/${p[0]}/service-envs/${se.id}/shell` }, 201);
});
