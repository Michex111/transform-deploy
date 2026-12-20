import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { NewSandbox, Sandbox, SandboxEnvInput, SandboxLogLine, Snapshot } from "@/lib/sandbox";
import { timeWindow } from "@/lib/timerange";
import { del, get, post, put } from "./client";
import type { ShellTicket } from "./types";

const base = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;
const KEY = (org: string) => ["sandbox", org];

/** Every sandbox, with how many may run at once and how many do. A running one past its timeout shows as stopped. */
export const useSandboxes = (org: string) => useQuery({ queryKey: [...KEY(org), "list"], enabled: !!org, refetchInterval: 15_000, queryFn: () => get<{ items: Sandbox[]; limit: number; running: number }>(`${base(org)}/sandboxes`) });
export const useSandbox = (org: string, id: string) => useQuery({ queryKey: [...KEY(org), "one", id], enabled: !!org && !!id, refetchInterval: 15_000, queryFn: () => get<Sandbox>(`${base(org)}/sandboxes/${id}`) });
export const useSandboxLogs = (org: string, id: string, status?: string) => useQuery({ queryKey: [...KEY(org), "logs", id, status ?? ""], enabled: !!org && !!id, queryFn: () => get<{ items: SandboxLogLine[] }>(`${base(org)}/sandboxes/${id}/logs`).then((r) => r.items) });
export const useSnapshots = (org: string) => useQuery({ queryKey: [...KEY(org), "snapshots"], enabled: !!org, queryFn: () => get<{ items: Snapshot[] }>(`${base(org)}/snapshots`).then((r) => r.items) });

export function useSandboxMutations(org: string) {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: KEY(org) }), qc.invalidateQueries({ queryKey: ["audit", org] })]);
  return {
    create: useMutation({ mutationFn: (b: NewSandbox) => post<Sandbox>(`${base(org)}/sandboxes`, b), onSuccess: done }),
    stop: useMutation({ mutationFn: (id: string) => post<Sandbox>(`${base(org)}/sandboxes/${id}/stop`), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${base(org)}/sandboxes/${id}`), onSuccess: done }),
    snapshot: useMutation({ mutationFn: (b: { id: string; name?: string }) => post<Snapshot>(`${base(org)}/sandboxes/${b.id}/snapshots`, { name: b.name }), onSuccess: done }),
    setEnv: useMutation({ mutationFn: (b: { id: string; env: SandboxEnvInput[] }) => put<Sandbox>(`${base(org)}/sandboxes/${b.id}/env`, { env: b.env }), onSuccess: done }),
    extend: useMutation({ mutationFn: (b: { id: string; minutes: number }) => post<Sandbox>(`${base(org)}/sandboxes/${b.id}/extend`, { minutes: b.minutes }), onSuccess: done }),
    removeSnapshot: useMutation({ mutationFn: (id: string) => del(`${base(org)}/snapshots/${id}`), onSuccess: done }),
  };
}
/** A one-use ticket (30 seconds) to open a shell in a running sandbox. */
export const createSandboxShellTicket = (org: string, id: string) => post<ShellTicket>(`${base(org)}/sandboxes/${id}/shell-tickets`);

export interface SandboxUsage {
  from: number;
  to: number;
  series: { t: number; created: number; running: number }[];
  sandboxes: { id: string; name: string; status: string; cpu_seconds: number; memory_gb: number; transfer_in: number; transfer_out: number }[];
}
export const useSandboxUsage = (org: string, range: { value: string; since?: string; until?: string }) => {
  const w = timeWindow(range.value, range.since, range.until);
  const from = Math.floor(w.from / 60_000) * 60;
  const to = Math.floor(w.to / 60_000) * 60;
  return useQuery({ queryKey: [...KEY(org), "usage", from, to], enabled: !!org, queryFn: () => get<SandboxUsage>(`${base(org)}/sandbox-usage?from=${from}&to=${to}`) });
};
