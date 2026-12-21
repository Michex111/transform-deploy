import { useQuery } from "@tanstack/react-query";
import { FILTER_KEYS, type ListMode, type Trace, type TraceFilters, type TraceList, type TracingConfig } from "@/lib/traces";
import { timeWindow } from "@/lib/timerange";
import { get } from "./client";

const se = (org: string, id: string) => `/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${id}`;
type Range = { value: string; since?: string; until?: string };

/** The window as epoch seconds, to the minute (so a query key holds still), or to the second when `live`. */
const window = (r: Range, live: boolean) => {
  const w = timeWindow(r.value, r.since, r.until);
  const unit = live ? 1000 : 60_000;
  return { from: Math.floor(w.from / unit) * (unit / 1000), to: Math.floor(w.to / unit) * (unit / 1000) };
};

export interface TraceParams {
  org: string;
  se: string;
  list: ListMode;
  range: Range;
  filters: TraceFilters;
  live?: boolean;
}
/** Spans or traces of a service environment, with the counts the filter lists show. Live polls every 5 seconds. */
export function useTraces(a: TraceParams) {
  const { from, to } = window(a.range, !!a.live);
  const q = new URLSearchParams({ from: String(from), to: String(to), list: a.list });
  for (const k of FILTER_KEYS) if (a.filters[k].length) q.set(k, a.filters[k].join(","));
  if (a.filters.q) q.set("q", a.filters.q);
  return useQuery({ queryKey: ["traces", a.org, a.se, q.toString()], enabled: !!a.org && !!a.se, refetchInterval: a.live ? 5000 : false, retry: false, placeholderData: (prev) => prev, queryFn: () => get<TraceList>(`${se(a.org, a.se)}/traces?${q}`) });
}
export const useTrace = (org: string, id: string, trace: string | undefined) => useQuery({ queryKey: ["trace", org, id, trace], enabled: !!org && !!id && !!trace, retry: false, queryFn: () => get<Trace>(`${se(org, id)}/traces/${trace}`) });
export const useTracingConfig = (org: string, id: string, enabled: boolean) => useQuery({ queryKey: ["tracing-config", org, id], enabled: enabled && !!org && !!id, queryFn: () => get<TracingConfig>(`${se(org, id)}/tracing/config`) });
