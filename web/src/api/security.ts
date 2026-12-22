import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get, patch, post } from "./client";
import type { CreatedLogDrain, LogDrain, Security, UsageHistory } from "./types";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export const useUsageHistory = (org: string, days: number) =>
  useQuery({ queryKey: ["usage-history", org, days], enabled: !!org, staleTime: 60_000, queryFn: () => get<UsageHistory>(`${o(org)}/usage/history?days=${days}`).then((r) => r.items) });

export const useSecurity = (org: string) => useQuery({ queryKey: ["security", org], enabled: !!org, queryFn: () => get<Security>(`${o(org)}/security`) });

export function useSecurityMutations(org: string) {
  const qc = useQueryClient();
  const set = (s: Security) => qc.setQueryData(["security", org], s);
  return {
    update: useMutation({ mutationFn: (b: { require_verified_commits: boolean }) => patch<Security>(`${o(org)}/security`, b), onSuccess: set }),
    revoke: useMutation({ mutationFn: () => post<Security>(`${o(org)}/security/revoke-tokens`), onSuccess: set }),
    remove: useMutation({ mutationFn: (id: string) => del(`${o(org)}/security/tokens/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ["security", org] }) }),
  };
}

export const useLogDrains = (org: string) => useQuery({ queryKey: ["log-drains", org], enabled: !!org, refetchInterval: 30_000, queryFn: () => get<{ items: LogDrain[] }>(`${o(org)}/log-drains`).then((r) => r.items) });

export function useLogDrainMutations(org: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["log-drains", org] });
  return {
    create: useMutation({ mutationFn: (b: { url: string; projects: string[] }) => post<CreatedLogDrain>(`${o(org)}/log-drains`, b), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${o(org)}/log-drains/${id}`), onSuccess: done }),
  };
}
