import { useQuery } from "@tanstack/react-query";
import type { Daemon, DriveRow } from "@/lib/drives";
import { get } from "./client";

const base = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;
/** Every service's disk in the organization, with what is provisioned and used in total. */
export const useDrives = (org: string) => useQuery({ queryKey: ["drives", org], enabled: !!org, queryFn: () => get<{ items: DriveRow[]; provisioned_bytes: number; used_bytes: number; limit_gb: number }>(`${base(org)}/disks`) });
/** A project's container services that run all the time. */
export const useDaemons = (org: string, project: string, environment?: string) =>
  useQuery({ queryKey: ["daemons", org, project, environment ?? ""], enabled: !!org && !!project, refetchInterval: 30_000, queryFn: () => get<{ items: Daemon[] }>(`${base(org)}/projects/${encodeURIComponent(project)}/daemons${environment ? `?environment=${encodeURIComponent(environment)}` : ""}`) });
