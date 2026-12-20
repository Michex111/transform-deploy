import { useQuery } from "@tanstack/react-query";
import { get } from "./client";
import type { RangeGates } from "@/lib/timerange";
import { timeWindow } from "@/lib/timerange";
import type { components } from "@/api/schema";

type S = components["schemas"];

/** What a plan includes of the platform areas. Not in the control plane's API yet: see API_REQUESTS.md. */
export type PlatformLimits = S["PlatformLimits"];
export const usePlatformLimits = (org: string) =>
  useQuery({ queryKey: ["platform-limits", org], enabled: !!org, staleTime: 60_000, queryFn: () => get<{ plan: string; limits: PlatformLimits }>(`/api/v1/orgs/${encodeURIComponent(org)}/platform-limits`) });

/** The time ranges the plan opens. While the limits load, everything shows open (a locked item never flashes). */
export const rangeGates = (l?: PlatformLimits): RangeGates => (l ? { pro: l.pro_ranges, plus: l.observability_plus } : {});

export type EdgeBucket = S["EdgeBucket"];
export type EdgeGroupRow = S["EdgeGroupRow"];
/** `environments` comes only with the observability summary. */
export type EdgeSummary = S["EdgeSummary"];
export type EdgeGroup = "service" | "route" | "path" | "host" | "method" | "status" | "ip" | "country" | "as_name" | "ua" | "bot" | "referrer" | "router" | "cache";

/**
 * What the edge served a service environment over a range: the request series and the biggest values of one dimension.
 * The window is rounded to the minute so the query does not change on every render.
 */
export function useEdgeSummary(org: string, serviceEnvId: string | undefined, range: { value: string; since?: string; until?: string }, group: EdgeGroup = "route", limit = 50) {
  const w = timeWindow(range.value, range.since, range.until);
  const from = Math.floor(w.from / 60_000) * 60;
  const to = Math.floor(w.to / 60_000) * 60;
  return useQuery({
    queryKey: ["edge-summary", org, serviceEnvId, from, to, group, limit],
    enabled: !!serviceEnvId,
    refetchInterval: 30_000,
    queryFn: () => get<EdgeSummary>(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${serviceEnvId}/edge/summary?from=${from}&to=${to}&group=${group}&limit=${limit}`),
  });
}
