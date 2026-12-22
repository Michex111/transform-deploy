import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, del, get } from "./client";
import type { Domain, EnvWarningList, SharedEnvList, SharedEnvVar } from "./types";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export const useSharedEnv = (org: string) => useQuery({ queryKey: ["shared-env", org], enabled: !!org, queryFn: () => get<SharedEnvList>(`${o(org)}/shared-env`).then((r) => r.items) });

export function useSharedEnvMutations(org: string) {
  const qc = useQueryClient();
  // Services pick shared variables up, so what each one reports changes too.
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["shared-env", org] }), qc.invalidateQueries({ queryKey: ["env", org] }), qc.invalidateQueries({ queryKey: ["deployments"] })]);
  return {
    set: useMutation({ mutationFn: ({ key, ...body }: { key: string; value?: string; secret: boolean; projects: string[] }) => api<SharedEnvVar>("PUT", `${o(org)}/shared-env/${encodeURIComponent(key)}`, body), onSuccess: done }),
    remove: useMutation({ mutationFn: (key: string) => del(`${o(org)}/shared-env/${encodeURIComponent(key)}`), onSuccess: done }),
  };
}

/** Secrets whose production value is used in another environment too (developers and up). */
export const useEnvWarnings = (org: string, projectId: string, enabled: boolean) =>
  useQuery({ queryKey: ["env-warnings", org, projectId], enabled: !!org && !!projectId && enabled, queryFn: () => get<EnvWarningList>(`${o(org)}/projects/${projectId}/env-warnings`).then((r) => r.items) });

export function useRedirectDomain(org: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, to }: { id: string; to: string | null }) => api<Domain>("PATCH", `${o(org)}/domains/${id}`, { redirect_to: to }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["domains", org] }),
  });
}
