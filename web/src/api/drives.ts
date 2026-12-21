import { timeWindow } from "@/lib/timerange";
import { useQuery } from "@tanstack/react-query";
import type { Daemon, DriveRow } from "@/lib/drives";
import { get } from "./client";

const base = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;
/** Every service's disk in the organization, with what is provisioned and used in total. */
export const useDrives = (org: string) => useQuery({ queryKey: ["drives", org], enabled: !!org, queryFn: () => get<{ items: DriveRow[]; provisioned_bytes: number; used_bytes: number; limit_gb: number }>(`${base(org)}/disks`) });
/** A project's container services that run all the time. */
export const useDaemons = (org: string, project: string, environment?: string, range?: { value: string; since?: string; until?: string }) => {
  // The window is cut to whole minutes so the key holds still between renders.
  const w = range ? timeWindow(range.value, range.since, range.until) : undefined;
  const from = w ? Math.floor(w.from / 60_000) * 60 : undefined;
  const to = w ? Math.floor(w.to / 60_000) * 60 : undefined;
  const query = [environment ? `environment=${encodeURIComponent(environment)}` : "", from ? `from=${from}&to=${to}` : ""].filter(Boolean).join("&");
  return useQuery({ queryKey: ["daemons", org, project, environment ?? "", from ?? 0, to ?? 0], enabled: !!org && !!project, refetchInterval: 30_000, queryFn: () => get<{ items: Daemon[] }>(`${base(org)}/projects/${encodeURIComponent(project)}/daemons${query ? `?${query}` : ""}`) });
};
