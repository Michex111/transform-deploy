import { useQueries } from "@tanstack/react-query";
import { useEffect } from "react";
import { get } from "@/api/client";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import type { ServiceEnv } from "@/api/types";

export type ServiceType = ServiceEnv["service_type"];

/**
 * A static site is files served from the edge: no process, so nothing that is about one. These are the pages under a
 * service (`/s/$se/…`) that only a container has (environment variables reach neither a static site's build nor its files). The sidebar, Find and the switcher leave them out for a static site.
 */
export const CONTAINER_PAGES = ["logs", "traces", "compute", "disk", "shell", "env", "settings/runtime", "observability/instances", "observability/disks"];

/** Does a service of this type have the page at `sub` (the path after `/s/$se/`)? */
export const hasPage = (type: ServiceType | undefined, sub: string) => type !== "static" || !CONTAINER_PAGES.some((p) => sub === p || sub.startsWith(`${p}/`));

const KEY = "service-types";
const known = (): Record<string, ServiceType> => {
  try {
    return (JSON.parse(localStorage.getItem(KEY) ?? "{}") as Record<string, ServiceType> | null) ?? {};
  } catch {
    return {};
  }
};

/**
 * The type of the service in the URL. While the services load it is the type this browser saw last, so that the sidebar
 * does not show rows and then take them away (a service never changes type).
 */
export function useServiceType(org: string | undefined, projectId: string | undefined, se: string | undefined): ServiceType | undefined {
  const envs = useServiceEnvs(org ?? "", projectId ?? "").data;
  useEffect(() => {
    if (!envs?.length) return;
    const was = known();
    if (envs.some((e) => was[e.id] !== e.service_type)) localStorage.setItem(KEY, JSON.stringify(Object.fromEntries([...Object.entries(was).slice(-500), ...envs.map((e) => [e.id, e.service_type])])));
  }, [envs]);
  if (!se) return undefined;
  return envs?.find((e) => e.id === se)?.service_type ?? known()[se];
}

/** Tells the static services of the whole organization apart (the traffic tables list every service without its type). */
export function useStaticServices(org: string): (serviceEnvId: string) => boolean {
  const projects = useProjects(org).data ?? [];
  const envs = useQueries({
    queries: projects.map((p) => ({ queryKey: ["service-envs", org, p.id, false], queryFn: () => get<{ items: ServiceEnv[] }>(`/api/v1/orgs/${encodeURIComponent(org)}/projects/${p.id}/service-envs`).then((r) => r.items) })),
  });
  const ids = new Set(envs.flatMap((q) => q.data ?? []).filter((e) => e.service_type === "static").map((e) => e.id));
  return (id) => ids.has(id);
}
