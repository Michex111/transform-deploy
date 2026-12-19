import { useServiceEnvs } from "@/api/hooks";
import type { ServiceEnv } from "@/api/types";

/** The service environments of a project and the selected one (`env` in the URL, else the first production one). */
export function useSelectedServiceEnv(org: string, projectId: string, envId: string | undefined) {
  const q = useServiceEnvs(org, projectId);
  const all = q.data ?? [];
  const selected: ServiceEnv | undefined = all.find((e) => e.id === envId) ?? all.find((e) => e.environment_name === "production") ?? all[0];
  return { ...q, all, selected };
}

export const serviceEnvLabel = (e: ServiceEnv) => `${e.service_name} · ${e.environment_name}`;
