import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { CdnSummary, Purge, PurgeKind, PurgeLayer, Redirect, RoutingHistoryEntry, RoutingRule } from "@/lib/cdn";
import { timeWindow } from "@/lib/timerange";
import { del, get, post, put } from "./client";

const cdn = (org: string, se: string) => `/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${se}/cdn`;
type Range = { value: string; since?: string; until?: string };
const win = (r: Range) => {
  const w = timeWindow(r.value, r.since, r.until);
  return `from=${Math.floor(w.from / 60_000) * 60}&to=${Math.floor(w.to / 60_000) * 60}`;
};

export const useCdnSummary = (org: string, se: string, range: Range) => useQuery({ queryKey: ["cdn", org, se, "summary", win(range)], enabled: !!org && !!se, refetchInterval: 30_000, queryFn: () => get<CdnSummary>(`${cdn(org, se)}/summary?${win(range)}`) });

export const usePurges = (org: string, se: string) => useQuery({ queryKey: ["cdn", org, se, "purges"], enabled: !!org && !!se, queryFn: () => get<{ items: Purge[] }>(`${cdn(org, se)}/purges`).then((r) => r.items) });
export function usePurge(org: string, se: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { kind: PurgeKind; tags?: string[]; paths?: string[]; layer?: PurgeLayer }) => post<Purge>(`${cdn(org, se)}/purge`, b),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["cdn", org, se, "purges"] }),
  });
}

export const useRedirects = (org: string, se: string) => useQuery({ queryKey: ["cdn", org, se, "redirects"], enabled: !!org && !!se, queryFn: () => get<{ items: Redirect[]; limit: number }>(`${cdn(org, se)}/redirects`) });
export function useRedirectMutations(org: string, se: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["cdn", org, se, "redirects"] });
  return {
    create: useMutation({ mutationFn: (b: Omit<Redirect, "id">) => post<Redirect>(`${cdn(org, se)}/redirects`, b), onSuccess: done }),
    update: useMutation({ mutationFn: ({ id, ...b }: Redirect) => put<Redirect>(`${cdn(org, se)}/redirects/${id}`, b), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${cdn(org, se)}/redirects/${id}`), onSuccess: done }),
    import: useMutation({ mutationFn: (items: Omit<Redirect, "id">[]) => post<{ added: number; skipped: number }>(`${cdn(org, se)}/redirects/import`, { items }), onSuccess: done }),
  };
}

export const useRoutes = (org: string, se: string) => useQuery({ queryKey: ["cdn", org, se, "routes"], enabled: !!org && !!se, queryFn: () => get<{ items: RoutingRule[]; limit: number }>(`${cdn(org, se)}/routes`) });
export const useRouteHistory = (org: string, se: string) => useQuery({ queryKey: ["cdn", org, se, "routes-history"], enabled: !!org && !!se, queryFn: () => get<{ items: RoutingHistoryEntry[] }>(`${cdn(org, se)}/routes/history`).then((r) => r.items) });
export function useRouteMutations(org: string, se: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["cdn", org, se] });
  return {
    create: useMutation({ mutationFn: (b: Omit<RoutingRule, "id">) => post<RoutingRule>(`${cdn(org, se)}/routes`, b), onSuccess: done }),
    update: useMutation({ mutationFn: ({ id, ...b }: RoutingRule) => put<RoutingRule>(`${cdn(org, se)}/routes/${id}`, b), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${cdn(org, se)}/routes/${id}`), onSuccess: done }),
    reorder: useMutation({ mutationFn: (ids: string[]) => put<{ items: RoutingRule[] }>(`${cdn(org, se)}/routes/order`, { ids }), onSuccess: done }),
  };
}
