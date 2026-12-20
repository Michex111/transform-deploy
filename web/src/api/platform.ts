import { useQuery } from "@tanstack/react-query";
import { get } from "./client";
import type { RangeGates } from "@/lib/timerange";
import { timeWindow } from "@/lib/timerange";

/** What a plan includes of the platform areas. Not in the control plane's API yet: see API_REQUESTS.md. */
export interface PlatformLimits {
  firewall: { rules: number; rate_limits: number; ip_blocks: number; bypasses: number };
  routing_rules: number;
  redirects: number;
  notebooks: number;
  alerts: number;
  blob_stores: number;
  sandboxes: number;
  pro_ranges: boolean;
  observability_plus: boolean;
  analytics: boolean;
  speed_insights: boolean;
}
export const usePlatformLimits = (org: string) =>
  useQuery({ queryKey: ["platform-limits", org], enabled: !!org, staleTime: 60_000, queryFn: () => get<{ plan: string; limits: PlatformLimits }>(`/api/v1/orgs/${encodeURIComponent(org)}/platform-limits`) });

/** The time ranges the plan opens. While the limits load, everything shows open (a locked item never flashes). */
export const rangeGates = (l?: PlatformLimits): RangeGates => (l ? { pro: l.pro_ranges, plus: l.observability_plus } : {});

export interface EdgeBucket {
  t: number;
  requests: number;
  s2xx: number;
  s3xx: number;
  s4xx: number;
  s5xx: number;
  hit: number;
  miss: number;
  bypass: number;
  bytes_out: number;
  bytes_in: number;
}
export interface EdgeGroupRow {
  key: string;
  /** For service groups, the service environment (and its project) the row is about. */
  ref?: string;
  project_id?: string;
  requests: number;
  errors: number;
  cached: number;
  miss: number;
  bypass: number;
  bytes_out: number;
  bytes_in: number;
  p75_ms: number;
  /** Twelve counts across the range, for the trend beside the number. */
  series: number[];
}
export interface EdgeSummary {
  from: number;
  to: number;
  step: number;
  total: number;
  series: EdgeBucket[];
  group: string;
  groups: EdgeGroupRow[];
}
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
