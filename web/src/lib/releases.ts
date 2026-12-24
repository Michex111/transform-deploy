import type { Build, Deployment, Push, ServiceEnv } from "@/api/types";

/**
 * What a deploy is doing before it has a deployment. The control plane makes a deployment only once its build is done, so
 * for the minutes before that (and for good, when the build fails) the push and its build are all there is to show.
 */
export interface PendingRelease {
  /** The push's id: the same from the first check to the end, so a row keeps its place. */
  id: string;
  state: "checking" | "queued" | "building" | "starting" | "failed" | "canceled" | "refused";
  push: Push;
  build?: Build;
  /** Why it did not build (a failed check or build, or a limit of the plan). */
  reason?: string;
}

/** States that change on their own, so whoever shows them keeps asking. */
export const isMoving = (r: PendingRelease) => ["checking", "queued", "building", "starting"].includes(r.state);

const CHECK_MAX = 10 * 60_000; // a push still being checked after this is stuck, not on its way
const START_MAX = 2 * 60_000; // a finished build becomes a deployment within moments

/** What a push decided for one service in one environment. */
export const decisionFor = (p: Push, se: Pick<ServiceEnv, "service_name" | "environment_name">) => p.decisions.find((d) => d.service === se.service_name && d.environment === se.environment_name);

/**
 * The releases of a service that are not deployments (yet), newest first: pushes being checked, builds queued or running,
 * and builds that failed or were canceled. `branch` is the environment's; `deployments` are the ones already listed.
 */
export function pendingReleases(pushes: Push[], builds: Build[], deployments: Deployment[], se: Pick<ServiceEnv, "service_name" | "environment_name">, branch: string, now = Date.now()): PendingRelease[] {
  const deployed = new Set(deployments.map((d) => d.build_id));
  const pushed = new Set(deployments.map((d) => d.push_id).filter(Boolean));
  const byId = new Map(builds.map((b) => [b.id, b]));
  const out: PendingRelease[] = [];
  const seen = new Set<string>();
  for (const push of [...pushes].sort((a, b) => b.received_at.localeCompare(a.received_at))) {
    if (pushed.has(push.id)) continue;
    const age = now - Date.parse(push.received_at);
    const ours = push.ref.replace("refs/heads/", "") === branch;
    if (push.status === "received" || push.status === "resolving") {
      if (ours && age < CHECK_MAX) out.push({ id: push.id, state: "checking", push });
      continue;
    }
    if (push.status === "failed") {
      if (ours) out.push({ id: push.id, state: "refused", push, reason: push.error ?? undefined });
      continue;
    }
    const d = decisionFor(push, se);
    if (!d) continue;
    if (d.outcome === "error") {
      out.push({ id: push.id, state: "refused", push, reason: d.reason });
      continue;
    }
    if (d.outcome !== "build" || !d.build_id || deployed.has(d.build_id) || seen.has(d.build_id)) continue;
    const build = byId.get(d.build_id);
    seen.add(d.build_id);
    if (!build) {
      // Its build was just made and is not in what was read last; anything older is past what was loaded.
      if (age < CHECK_MAX) out.push({ id: push.id, state: "queued", push });
      continue;
    }
    if (build.status === "queued") out.push({ id: push.id, state: "queued", push, build });
    else if (build.status === "running") out.push({ id: push.id, state: "building", push, build });
    else if (build.status === "failed") out.push({ id: push.id, state: "failed", push, build, reason: build.error ?? undefined });
    else if (build.status === "canceled") out.push({ id: push.id, state: "canceled", push, build });
    else if (build.finished_at && now - Date.parse(build.finished_at) < START_MAX) out.push({ id: push.id, state: "starting", push, build });
  }
  return out;
}

/** Are there builds worth asking for: decisions that built something no listed deployment has? */
export const wantsBuilds = (pushes: Push[], deployments: Deployment[], se: Pick<ServiceEnv, "service_name" | "environment_name">) => {
  const deployed = new Set(deployments.map((d) => d.build_id));
  return pushes.some((p) => {
    const d = decisionFor(p, se);
    return d?.outcome === "build" && !!d.build_id && !deployed.has(d.build_id);
  });
};
