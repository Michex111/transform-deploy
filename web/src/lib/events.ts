import type { LucideIcon } from "lucide-react";
import { AlertTriangle, Siren, ArrowUpCircle, Ban, CheckCircle2, CircleDot, HardDrive, Pause, Play, RefreshCw, Rocket, Settings, SkipForward, Terminal, Trash2, Undo2, XCircle } from "lucide-react";
import type { ApiEvent } from "@/api/types";

export type Tone = "ok" | "bad" | "warn" | "info" | "muted";
export interface EventView {
  icon: LucideIcon;
  tone: Tone;
  /** "<subject> <what happened>", without the service name (the row adds it). */
  text: string;
}

/** Filter groups for the timeline: label, and the kinds each covers. */
export const EVENT_GROUPS: { id: string; label: string; prefixes: string[] }[] = [
  { id: "deploys", label: "Deployments", prefixes: ["deploy."] },
  { id: "instances", label: "Instances", prefixes: ["instance."] },
  { id: "service", label: "Services", prefixes: ["service.", "settings."] },
  { id: "disk", label: "Disk", prefixes: ["disk."] },
  { id: "shell", label: "Shell", prefixes: ["shell."] },
  { id: "alerts", label: "Alerts", prefixes: ["alert."] },
  { id: "org", label: "Organization", prefixes: ["org."] },
];

const ALL_KINDS: string[] = [
  "alert.fired", "deploy.started", "deploy.succeeded", "deploy.failed", "deploy.canceled", "deploy.skipped",
  "org.plan_changed", "org.suspended", "org.resumed", "settings.changed",
  "service.suspended", "service.resumed", "service.deleted", "service.restored",
  "instance.crashed", "instance.oom", "instance.restarted", "instance.unhealthy",
  "disk.nearly_full", "disk.full", "disk.host_unavailable", "disk.removed", "shell.opened", "shell.closed",
];
/** The event kinds in a group (what the `kind` query parameter is repeated with). */
export const kindsOfGroup = (id: string | undefined) => {
  const g = EVENT_GROUPS.find((x) => x.id === id);
  return g ? ALL_KINDS.filter((k) => g.prefixes.some((p) => k.startsWith(p))) : [];
};

const str = (v: unknown) => (typeof v === "string" ? v : undefined);

/**
 * What an event says, from its kind and payload. A kind this build does not know (the registry grows) still renders:
 * its name, with the dots made readable.
 */
export function describeEvent(e: ApiEvent): EventView {
  const p = e.payload ?? {};
  // Not in the generated list of kinds yet (see API_REQUESTS.md); written as text so the type check does not mind.
  if ((e.kind as string) === "alert.fired") return { icon: Siren, tone: "bad", text: `Alert “${str(p.alert) ?? "alert"}” fired${str(p.summary) ? `: ${str(p.summary)}` : ""}` };
  switch (e.kind) {
    case "deploy.started": return { icon: Rocket, tone: "info", text: `Deployment started${str(p.message) ? `: ${str(p.message)}` : ""}` };
    case "deploy.succeeded": return { icon: CheckCircle2, tone: "ok", text: `Deployment is live${str(p.message) ? `: ${str(p.message)}` : ""}` };
    case "deploy.failed": return { icon: XCircle, tone: "bad", text: `Deployment failed${str(p.error) ? `: ${str(p.error)}` : ""}` };
    case "deploy.canceled": return { icon: Ban, tone: "muted", text: "Deployment canceled" };
    case "deploy.skipped": return { icon: SkipForward, tone: "muted", text: "Deployment skipped: this release is already running" };
    case "org.plan_changed": return { icon: ArrowUpCircle, tone: "info", text: `Plan changed from ${str(p.from) ?? "?"} to ${str(p.to) ?? "?"}` };
    case "org.suspended": return { icon: Pause, tone: "bad", text: `Organization suspended${str(p.reason) ? `: ${str(p.reason)}` : ""}` };
    case "org.resumed": return { icon: Play, tone: "ok", text: "Organization suspension lifted" };
    case "settings.changed": return { icon: Settings, tone: "info", text: `Settings changed${Array.isArray(p.keys) ? `: ${(p.keys as string[]).join(", ")}` : ""}` };
    case "service.suspended": return { icon: Pause, tone: "warn", text: "Service stopped" };
    case "service.resumed": return { icon: Play, tone: "ok", text: "Service started again" };
    case "service.deleted": return { icon: Trash2, tone: "warn", text: "Service deleted from this environment" };
    case "service.restored": return { icon: Undo2, tone: "ok", text: "Service restored" };
    case "instance.crashed": return { icon: AlertTriangle, tone: "bad", text: `Instance ${p.instance ?? ""} exited on its own${p.exit_code !== undefined ? ` (exit code ${String(p.exit_code)})` : ""}`.replace("  ", " ") };
    case "instance.oom": return { icon: AlertTriangle, tone: "bad", text: "Instance was killed for using more memory than its limit" };
    case "instance.restarted": return { icon: RefreshCw, tone: "info", text: "Instance restarted" };
    case "instance.unhealthy": return { icon: AlertTriangle, tone: "warn", text: "Health check started failing" };
    case "disk.nearly_full": return { icon: HardDrive, tone: "warn", text: "Disk is 80% full" };
    case "disk.full": return { icon: HardDrive, tone: "bad", text: "Disk is full" };
    case "disk.host_unavailable": return { icon: HardDrive, tone: "bad", text: "The host that holds the disk is unavailable" };
    case "disk.removed": return { icon: HardDrive, tone: "muted", text: "Disk data deleted" };
    case "shell.opened": return { icon: Terminal, tone: "muted", text: "Shell opened" };
    case "shell.closed": return { icon: Terminal, tone: "muted", text: "Shell closed" };
    default: return { icon: CircleDot, tone: "muted", text: String(e.kind).replace(/[._]/g, " ") };
  }
}

export const TONE_CLASS: Record<Tone, string> = { ok: "text-teal", bad: "text-red", warn: "text-amber", info: "text-blue-text", muted: "text-muted" };
