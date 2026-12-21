import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Analytics, AnalyticsConfig, Filter } from "@/lib/analytics";
import { encodeFilters } from "@/lib/analytics";
import type { Device, Insights, InsightsConfig, MetricId, NavType, Pct } from "@/lib/insights";
import { timeWindow } from "@/lib/timerange";
import { get, put } from "./client";

const base = (org: string, se: string) => `/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${se}`;
type Range = { value: string; since?: string; until?: string };
const win = (r: Range) => {
  const w = timeWindow(r.value, r.since, r.until);
  // Whole minutes, so the query key does not change every render.
  return `from=${Math.floor(w.from / 60_000) * 60}&to=${Math.floor(w.to / 60_000) * 60}`;
};

type Kind = "analytics" | "insights";
/** Whether the service has it on. Everything else waits for this. */
export const useWebConfig = <K extends Kind>(kind: K, org: string, se: string) =>
  useQuery({ queryKey: ["web", kind, org, se, "config"], enabled: !!org && !!se, queryFn: () => get<K extends "analytics" ? AnalyticsConfig : InsightsConfig>(`${base(org, se)}/${kind}/config`) });
export function useWebToggle(kind: Kind, org: string, se: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (enabled: boolean) => put(`${base(org, se)}/${kind}/config`, { enabled }), onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["web", kind, org, se] }), qc.invalidateQueries({ queryKey: ["audit", org] })]) });
}

export const useAnalytics = (org: string, se: string, range: Range, filters: Filter[], enabled: boolean) => {
  const f = encodeFilters(filters);
  return useQuery({ queryKey: ["web", "analytics", org, se, "data", win(range), f ?? ""], enabled: enabled && !!org && !!se, refetchInterval: 60_000, placeholderData: keepPreviousData, queryFn: () => get<Analytics>(`${base(org, se)}/analytics?${win(range)}${f ? `&filter=${encodeURIComponent(f)}` : ""}`) });
};

export interface InsightsArgs {
  device: Device;
  metric: MetricId;
  pct: Pct;
  nav: NavType;
}
export const useInsights = (org: string, se: string, range: Range, a: InsightsArgs, enabled: boolean) =>
  useQuery({ queryKey: ["web", "insights", org, se, "data", win(range), a.device, a.metric, a.pct, a.nav], enabled: enabled && !!org && !!se, refetchInterval: 60_000, placeholderData: keepPreviousData, queryFn: () => get<Insights>(`${base(org, se)}/insights?${win(range)}&device=${a.device}&metric=${a.metric}&pct=${a.pct}&nav=${a.nav}`) });
