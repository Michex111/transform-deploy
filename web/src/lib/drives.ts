import type { DiskState } from "@/api/types";
import type { components } from "@/api/schema";

type S = components["schemas"];

/** One service's disk, as the org-wide Drives page lists it. */
export type DriveRow = S["DriveRow"];
export type DriveStatus = "attached" | "detached" | "removing" | "removed";
/** Attached: the service uses it. Detached: still there, no service uses it. Removing: waiting for deletion. */
export function driveStatus(d: Pick<DiskState, "attached" | "status">): DriveStatus {
  if (d.status === "removed") return "removed";
  if (d.status === "removing") return "removing";
  return d.attached ? "attached" : "detached";
}
export const DRIVE_STATUS_LABEL: Record<DriveStatus, string> = { attached: "Attached", detached: "Detached", removing: "Waiting for deletion", removed: "Deleted" };
export const usedPct = (d: Pick<DiskState, "size_bytes" | "used_bytes">) => (d.size_bytes && d.size_bytes > 0 ? Math.min(100, Math.round(((d.used_bytes ?? 0) / d.size_bytes) * 100)) : 0);

/** A container service that runs all the time, as the project's Daemons page lists it. */
export type Daemon = S["Daemon"];
export const DAEMON_STATE_LABEL: Record<Daemon["state"], string> = { running: "Running", degraded: "Degraded", stopped: "Stopped", building: "Deploying" };
/** "3 d 4 h", "5 h 10 min", "42 min". */
export function uptime(since: string | null, now = Date.now()): string {
  if (!since) return "";
  const m = Math.max(0, Math.floor((now - Date.parse(since)) / 60_000));
  if (m >= 1440) return `${Math.floor(m / 1440)} d ${Math.floor((m % 1440) / 60)} h`;
  if (m >= 60) return `${Math.floor(m / 60)} h ${m % 60} min`;
  return `${m} min`;
}
