import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { get, post } from "./client";
import type { Deployment, InstancesState, ServiceSettings } from "./types";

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
  useQuery({ queryKey: ["instances", org, serviceEnvId], enabled: !!serviceEnvId, refetchInterval: 15_000, queryFn: () => get<InstancesState>(`${se(org, serviceEnvId!)}/instances`) });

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
