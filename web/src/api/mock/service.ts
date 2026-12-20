/** The service console: redeploy and rollback, instances, settings. */
import { allDeployments, buildOf, db, dep } from "./data";
import { audit, needs } from "./org";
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
  const count = se.id === "se-1" ? 2 : 1;
  return json({
    instance_type: "small", cpu: 0.5, memory_bytes: 512 * 2 ** 20, deployed: count, desired: count, deployment_id: null,
    instances: Array.from({ length: count }, (_, i) => ({
      instance: i, app: `s-${se.id}${i ? `-${i}` : ""}`, host: `host-${i + 1}`, host_id: `h-${i + 1}`, port: 8000 + i, state: "running", draining: false,
      running_since: new Date(Date.now() - (95 + i) * 60_000).toISOString(), restarts: i === 0 && se.id === "se-1" ? 1 : 0, cpu_pct: 18 + i * 7, memory_bytes: (210 + i * 40) * 2 ** 20,
    })),
  });
});

route("GET", `${O}/settings`, ({ p }) => {
  const se = envOf(p[1]!);
  if (!se) return problem(404, "Service not found");
  const staging = se.environment_name === "staging";
  const settings = se.service_type === "static"
    ? [{ key: "static.dir", kind: "string", doc: "Directory of the build output to serve", value: "dist", from: "transform.yaml", file: "transform.yaml" }]
    : [
        { key: "run.instances", kind: "int", doc: "How many copies of the service run (1 to 100, within the plan)", value: se.id === "se-1" ? "2" : "1", from: se.id === "se-1" ? "transform.yaml" : "default", file: se.id === "se-1" ? "transform.yaml" : undefined },
        { key: "run.instance_type", kind: "string", doc: "The size of each instance", value: "small", from: staging ? "override" : "transform.yaml", file: staging ? undefined : "transform.yaml" },
        { key: "run.port", kind: "int", doc: "The port the process listens on", value: "8000", from: "transform.yaml", file: "transform.yaml" },
      ];
  const overrides = Object.fromEntries(settings.filter((s) => s.from === "override").map((s) => [s.key, s.value]));
  return json({ service_env_id: se.id, version: Object.keys(overrides).length, settings, overrides });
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
