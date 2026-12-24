import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, get, post } from "./client";
import type { Deployment, DiskState, InstancesState, ServiceEnv, ServiceSettings, ShellTicket } from "./types";

const se = (org: string, id: string) => `/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${id}`;

/**
 * Deploy a build that exists. With `build_id` it rolls the service to that build; without, it redeploys what runs now
 * (which also picks up changed environment variables).
 */
export function useCreateDeployment(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { build_id?: string }) => post<Deployment>(`${se(org, serviceEnvId!)}/deployments`, b),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["deployments"] }), qc.invalidateQueries({ queryKey: ["service-envs", org] }), qc.invalidateQueries({ queryKey: ["env", org] }), qc.invalidateQueries({ queryKey: ["events", org] })]),
  });
}

export const useInstances = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["instances", org, serviceEnvId], enabled: !!serviceEnvId, refetchInterval: 10_000, queryFn: () => get<InstancesState>(`${se(org, serviceEnvId!)}/instances`) });

export const useServiceSettings = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["settings", org, serviceEnvId], enabled: !!serviceEnvId, queryFn: () => get<ServiceSettings>(`${se(org, serviceEnvId!)}/settings`) });

/** Stop a deployment that has not finished. The release that is running stays live. */
export function useCancelDeployment(org: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => post<Deployment>(`/api/v1/orgs/${encodeURIComponent(org)}/deployments/${id}/cancel`),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["deployments"] }), qc.invalidateQueries({ queryKey: ["deployment"] }), qc.invalidateQueries({ queryKey: ["events", org] })]),
  });
}

/** Stop a queued or running build; the deployment waiting on it is canceled with it. */
export function useCancelBuild(org: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (buildId: string) => post(`/api/v1/orgs/${encodeURIComponent(org)}/builds/${buildId}/cancel`),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["build"] }), qc.invalidateQueries({ queryKey: ["deployment"] }), qc.invalidateQueries({ queryKey: ["deployments"] })]),
  });
}

export const useDisk = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["disk", org, serviceEnvId], enabled: !!serviceEnvId, refetchInterval: 30_000, queryFn: () => get<DiskState>(`${se(org, serviceEnvId!)}/disk`) });

/** Delete the data of a detached disk now, without waiting for the retention period (admin). It cannot be brought back. */
export function useDeleteDisk(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<DiskState>("DELETE", `${se(org, serviceEnvId!)}/disk`),
    onSuccess: (d) => {
      qc.setQueryData(["disk", org, serviceEnvId], d);
      void qc.invalidateQueries({ queryKey: ["events", org] });
    },
  });
}

/** A one-use ticket to open a shell in one instance (developer; the plan must include shells). Good for 30 seconds. */
export const createShellTicket = (org: string, serviceEnvId: string, instance: number) => post<ShellTicket>(`${se(org, serviceEnvId)}/shell-tickets`, { instance });

const refresh = (qc: ReturnType<typeof useQueryClient>, org: string) => Promise.all([qc.invalidateQueries({ queryKey: ["service-envs", org] }), qc.invalidateQueries({ queryKey: ["project", org] }), qc.invalidateQueries({ queryKey: ["events", org] }), qc.invalidateQueries({ queryKey: ["instances", org] })]);

/** Override or restore settings (developer). transform.yaml stays the base. A deployed service is re-resolved so the change takes effect. */
export function useUpdateSettings(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { set?: Record<string, string>; unset?: string[] }) => api<{ settings: ServiceSettings; push_id?: string | null }>("PATCH", `${se(org, serviceEnvId!)}/settings`, b),
    onSuccess: (r) => {
      qc.setQueryData(["settings", org, serviceEnvId], r.settings);
      return Promise.all([qc.invalidateQueries({ queryKey: ["pushes", org] }), qc.invalidateQueries({ queryKey: ["deployments"] }), qc.invalidateQueries({ queryKey: ["instances", org] }), qc.invalidateQueries({ queryKey: ["events", org] })]);
    },
  });
}

/** Wake a sleeping service now (developer). It answers with how long the wake took. */
export function useWake(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => post<{ woke_in_ms: number }>(`${se(org, serviceEnvId!)}/wake`, {}),
    onSuccess: () => refresh(qc, org).then(() => qc.invalidateQueries({ queryKey: ["instances", org] })),
  });
}

/** Suspend (developer) stops the service; Resume starts it again. Delete (admin) takes it out of use; Restore brings it back. */
export function useServiceLifecycle(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  const run = (method: "POST" | "DELETE", action?: string) => api<ServiceEnv>(method, `${se(org, serviceEnvId!)}${action ? `/${action}` : ""}`, method === "POST" ? {} : undefined);
  const opts = { onSuccess: () => refresh(qc, org) };
  return {
    suspend: useMutation({ mutationFn: () => run("POST", "suspend"), ...opts }),
    resume: useMutation({ mutationFn: () => run("POST", "resume"), ...opts }),
    remove: useMutation({ mutationFn: () => run("DELETE"), ...opts }),
    restore: useMutation({ mutationFn: () => run("POST", "restore"), ...opts }),
  };
}
