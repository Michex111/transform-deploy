/** Org-wide disks (Drives) and a project's long-running services (Daemons), derived from the service envs the mock already has. */
import { driveStatus, type Daemon, type DriveRow } from "@/lib/drives";
import { db } from "./data";
import { json, problem, route } from "./router";
import { settingsOf } from "./service";

const O = "/api/v1/orgs/{org}";
const owner = (seId: string) => {
  for (const [pid, list] of Object.entries(db.serviceEnvs)) {
    const se = list.find((e) => e.id === seId);
    if (se) return { se, project: db.projects.find((p) => p.id === pid)! };
  }
  return undefined;
};

route("GET", `${O}/disks`, () => {
  const items: DriveRow[] = Object.entries(db.disks).flatMap(([seId, d]) => {
    const o = owner(seId);
    if (!o || !d.status) return [];
    return [{ ...d, service_env_id: seId, project_id: o.project.id, project_name: o.project.full_name, service_name: o.se.service_name, environment_name: o.se.environment_name }];
  });
  const live = items.filter((d) => driveStatus(d) !== "removed");
  return json({ items, provisioned_bytes: live.reduce((a, d) => a + (d.size_bytes ?? 0), 0), used_bytes: live.reduce((a, d) => a + (d.used_bytes ?? 0), 0), limit_gb: db.plans.find((p) => p.id === db.planId)!.limits.disk_max_gb });
});

/** When each service last restarted, in minutes ago: what the Restarts column counts inside the chosen window. */
const RESTARTS: Record<string, number[]> = { "se-1": [95, 60 * 30, 60 * 24 * 5] };
route("GET", `${O}/projects/{project}/daemons`, ({ p, q }) => {
  const list = db.serviceEnvs[p[1]!];
  if (!list) return problem(404, "Project not found");
  const to = q.get("to") ? Number(q.get("to")) * 1000 : Date.now();
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 60 * 60_000;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const env = q.get("environment");
  const items: Daemon[] = list
    .filter((e) => e.service_type === "container" && (e.service_status ?? "active") === "active" && (!env || e.environment_name === env))
    .map((e) => {
      const desired = Number(settingsOf(e).settings.find((x) => x.key === "run.instances")?.value ?? 1);
      const deps = db.deployments[e.id] ?? [];
      const live = deps.find((d) => d.id === e.current_deployment_id);
      const building = deps.some((d) => d.status === "in_progress" || d.status === "pending");
      const running = desired; // the mock keeps every wanted instance up
      return {
        service_env_id: e.id, service_name: e.service_name, environment_name: e.environment_name,
        state: desired === 0 ? "stopped" : building ? "building" : running < desired ? "degraded" : "running",
        instances_running: running, instances_desired: desired,
        instance_type: String(settingsOf(e).settings.find((x) => x.key === "run.instance_type")?.value ?? "small"),
        running_since: desired === 0 ? null : new Date(Date.now() - (95 + (e.id === "se-1" ? 60 * 24 * 2 : 0)) * 60_000).toISOString(),
        last_deploy_at: live?.finished_at ?? live?.created_at ?? null, last_deploy_sha: e.deployed_sha ?? null,
        restarts: (RESTARTS[e.id] ?? []).filter((m) => { const t = Date.now() - m * 60_000; return t >= from && t <= to; }).length,
      } satisfies Daemon;
    });
  return json({ items });
});
