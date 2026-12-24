import type { Build, Deployment } from "@/api/types";
import type { Status } from "@/components/app/status-dot";

/** Deployment states in the words the dashboard uses. */
export function deploymentStatus(d: Pick<Deployment, "status">): { status: Status; label: string } {
  switch (d.status) {
    case "succeeded": return { status: "ready", label: "Ready" };
    case "in_progress": return { status: "building", label: "Deploying" }; // its build is done: that is when a deployment is made
    case "pending": return { status: "queued", label: "Queued" };
    case "failed": return { status: "error", label: "Error" };
    case "canceled": return { status: "canceled", label: "Canceled" };
    case "superseded": return { status: "canceled", label: "Superseded" };
    case "skipped": return { status: "canceled", label: "Skipped" };
  }
}

export const buildStatus = (b: Pick<Build, "status">): Status => ({ succeeded: "ready", running: "building", queued: "queued", failed: "error", canceled: "canceled" })[b.status] as Status;

export const TRIGGER_LABEL: Record<Deployment["trigger"], string> = {
  push: "Push to branch",
  manual: "Manual deploy",
  rollback: "Rollback",
  env_change: "Environment change",
  scale: "Scaling",
};

/** The label of a trigger; one this build does not know (the control plane may be newer) is made readable. */
export const triggerLabel = (t: string): string => (TRIGGER_LABEL as Record<string, string>)[t] ?? (t.charAt(0).toUpperCase() + t.slice(1)).replace(/_/g, " ");

/** The colour of an instance's state dot (running, draining, stopped, unknown, host_offline). */
export const INSTANCE_DOT: Record<string, string> = { running: "bg-teal", draining: "bg-amber", host_offline: "bg-red", stopped: "bg-[var(--ds-gray-600)]", sleeping: "bg-[var(--ds-gray-600)]", unknown: "bg-[var(--ds-gray-600)]" };
export const instanceState = (s: string) => s.replace("_", " ");
