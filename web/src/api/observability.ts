import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { AlertRule, Notebook, QueryResult, QuerySpec } from "@/lib/observability";
import { timeWindow } from "@/lib/timerange";
import { del, get, patch, post, put } from "./client";
import type { EdgeGroup, EdgeSummary } from "./platform";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}/observability`;
type Range = { value: string; since?: string; until?: string };
/** A range as epoch seconds rounded to the minute, so a query key stays put between renders. */
const window = (r: Range) => {
  const w = timeWindow(r.value, r.since, r.until);
  return { from: Math.floor(w.from / 60_000) * 60, to: Math.floor(w.to / 60_000) * 60 };
};

export type ObsSummary = EdgeSummary & { environments: string[] };

/** Requests across the services in scope (all of them, one environment name, or one service environment), grouped by one dimension. */
export function useObsSummary(org: string, a: { serviceEnvId?: string; env?: string; range: Range; group: EdgeGroup; limit?: number }) {
  const { from, to } = window(a.range);
  const q = new URLSearchParams({ from: String(from), to: String(to), group: a.group, limit: String(a.limit ?? 50) });
  if (a.serviceEnvId) q.set("service_env", a.serviceEnvId);
  if (a.env) q.set("env", a.env);
  return useQuery({ queryKey: ["obs-summary", org, q.toString()], enabled: !!org, refetchInterval: 30_000, queryFn: () => get<ObsSummary>(`${o(org)}/summary?${q}`) });
}

export function useObsQuery(org: string, spec: QuerySpec, range: Range, enabled = true) {
  const { from, to } = window(range);
  return useQuery({ queryKey: ["obs-query", org, spec, from, to], enabled: !!org && enabled, queryFn: () => post<QueryResult>(`${o(org)}/query`, { ...spec, from, to }) });
}

export const useNotebooks = (org: string) => useQuery({ queryKey: ["notebooks", org], enabled: !!org, queryFn: () => get<{ items: Notebook[] }>(`${o(org)}/notebooks`).then((r) => r.items) });
export const useNotebook = (org: string, id: string | undefined) => useQuery({ queryKey: ["notebook", org, id], enabled: !!org && !!id, queryFn: () => get<Notebook>(`${o(org)}/notebooks/${id}`) });
export function useNotebookMutations(org: string) {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["notebooks", org] }), qc.invalidateQueries({ queryKey: ["notebook", org] })]);
  return {
    create: useMutation({ mutationFn: (b: { name: string; cells?: Notebook["cells"] }) => post<Notebook>(`${o(org)}/notebooks`, b), onSuccess: done }),
    update: useMutation({ mutationFn: (b: { id: string; name?: string; cells?: Notebook["cells"] }) => put<Notebook>(`${o(org)}/notebooks/${b.id}`, { name: b.name, cells: b.cells }), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${o(org)}/notebooks/${id}`), onSuccess: done }),
  };
}

export const useAlerts = (org: string) => useQuery({ queryKey: ["alerts", org], enabled: !!org, refetchInterval: 60_000, queryFn: () => get<{ items: AlertRule[] }>(`${o(org)}/alerts`).then((r) => r.items) });
export function useAlertMutations(org: string) {
  const qc = useQueryClient();
  // A new or changed alert may have fired, which puts an item in the bell.
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["alerts", org] }), qc.invalidateQueries({ queryKey: ["events", org] })]);
  return {
    create: useMutation({ mutationFn: (b: Pick<AlertRule, "name" | "query" | "window_min" | "op" | "threshold">) => post<AlertRule>(`${o(org)}/alerts`, b), onSuccess: done }),
    toggle: useMutation({ mutationFn: (b: { id: string; enabled: boolean }) => patch<AlertRule>(`${o(org)}/alerts/${b.id}`, { enabled: b.enabled }), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${o(org)}/alerts/${id}`), onSuccess: done }),
  };
}
