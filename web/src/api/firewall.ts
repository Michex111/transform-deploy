import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { FwAuditEntry, FwBots, FwConfig, FwState, FwTraffic, PersistentAction } from "@/lib/firewall";
import { timeWindow } from "@/lib/timerange";
import { del, get, post, put } from "./client";

const fw = (org: string, se: string) => `/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${se}/firewall`;
type Range = { value: string; since?: string; until?: string };
const window = (r: Range) => {
  const w = timeWindow(r.value, r.since, r.until);
  return { from: Math.floor(w.from / 60_000) * 60, to: Math.floor(w.to / 60_000) * 60 };
};
const win = (r: Range) => {
  const w = window(r);
  return `from=${w.from}&to=${w.to}`;
};

/** The live and draft configuration, what is staged between them, and whether Attack Mode is on. */
export const useFwState = (org: string, se: string) => useQuery({ queryKey: ["fw", org, se, "config"], enabled: !!org && !!se, queryFn: () => get<FwState>(`${fw(org, se)}/config`) });

export function useFwMutations(org: string, se: string) {
  const qc = useQueryClient();
  const done = (s?: FwState) => {
    if (s) qc.setQueryData(["fw", org, se, "config"], s);
    return Promise.all([qc.invalidateQueries({ queryKey: ["fw", org, se] }), qc.invalidateQueries({ queryKey: ["audit", org] })]);
  };
  return {
    save: useMutation({ mutationFn: (config: FwConfig) => put<FwState>(`${fw(org, se)}/config`, { config }), onSuccess: done }),
    publish: useMutation({ mutationFn: () => post<FwState>(`${fw(org, se)}/publish`), onSuccess: done }),
    discard: useMutation({ mutationFn: () => post<FwState>(`${fw(org, se)}/discard`), onSuccess: done }),
    attack: useMutation({ mutationFn: (b: { enabled: boolean; hours?: number }) => put<FwState>(`${fw(org, se)}/attack-mode`, b), onSuccess: done }),
    removePersistent: useMutation({ mutationFn: (id: string) => del(`${fw(org, se)}/persistent-actions/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ["fw", org, se, "persistent"] }) }),
  };
}

/** What the live firewall did with the traffic: a series by decision, and the biggest values of one dimension. */
export const useFwTraffic = (org: string, se: string, range: Range, group: string, actions: string[] = [], filter = "") =>
  useQuery({ queryKey: ["fw", org, se, "traffic", win(range), group, actions.join(), filter], enabled: !!org && !!se, refetchInterval: 30_000, queryFn: () => get<FwTraffic>(`${fw(org, se)}/traffic?${win(range)}&group=${group}${actions.length ? `&action=${actions.join(",")}` : ""}${filter ? `&filter=${encodeURIComponent(filter)}` : ""}`) });
export const useFwBots = (org: string, se: string, range: Range) => useQuery({ queryKey: ["fw", org, se, "bots", win(range)], enabled: !!org && !!se, queryFn: () => get<FwBots>(`${fw(org, se)}/bots?${win(range)}`) });
export const useFwAudit = (org: string, se: string, range: Range, kind?: string) => useQuery({ queryKey: ["fw", org, se, "audit", win(range), kind ?? ""], enabled: !!org && !!se, queryFn: () => get<{ items: FwAuditEntry[] }>(`${fw(org, se)}/audit?${win(range)}${kind ? `&kind=${kind}` : ""}`).then((r) => r.items) });
export const usePersistentActions = (org: string, se: string, range: Range) => useQuery({ queryKey: ["fw", org, se, "persistent", win(range)], enabled: !!org && !!se, queryFn: () => get<{ items: PersistentAction[] }>(`${fw(org, se)}/persistent-actions?${win(range)}`).then((r) => r.items) });
