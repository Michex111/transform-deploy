import { useServiceEnvs } from "@/api/hooks";
import type { ServiceEnv } from "@/api/types";

/**
 * The service environments of a project and the one the URL names (`/s/$se`). `selected` is undefined until they load and
 * stays undefined for an id that is not in the project; `missing` says which of the two it is.
 */
export function useSelectedServiceEnv(org: string, projectId: string, serviceEnvId: string | undefined, includeDeleted = false) {
  const q = useServiceEnvs(org, projectId, includeDeleted);
  const all = q.data ?? [];
  const selected: ServiceEnv | undefined = all.find((e) => e.id === serviceEnvId);
  return { ...q, all, selected, missing: !q.isLoading && !!q.data && !selected };
}

export const serviceEnvLabel = (e: ServiceEnv) => `${e.service_name} · ${e.environment_name}`;
