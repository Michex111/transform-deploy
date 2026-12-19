import { useQuery, type QueryClient } from "@tanstack/react-query";
import { ApiError, apiText, get, qs, setCsrf } from "./client";
import type { Build, DeploymentDetail, Deployment, MetricsResult, Me, Project, ProjectDetail, RuntimeLogLine, ServiceEnv } from "./types";
import { parseNdjson } from "@/lib/stream";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export const meQuery = {
  queryKey: ["me"],
  queryFn: async () => {
    const me = await get<Me>("/api/v1/me");
    setCsrf(me.csrf_token);
    return me;
  },
  staleTime: 60_000,
  retry: (n: number, e: unknown) => !(e instanceof ApiError && e.status === 401) && n < 2,
} as const;

export const useMe = () => useQuery(meQuery);

export const useProjects = (org: string) =>
  useQuery({ queryKey: ["projects", org], enabled: !!org, queryFn: () => get<{ items: Project[] }>(`${o(org)}/projects`).then((r) => r.items) });

export const useProject = (org: string, id: string) =>
  useQuery({ queryKey: ["project", org, id], queryFn: () => get<ProjectDetail>(`${o(org)}/projects/${id}`) });

export interface PushLite { id: string; message: string; after_sha: string; pusher: string }
/** Commit messages for push-triggered deployments, keyed by push id. */
export const usePushes = (org: string, projectId: string) =>
  useQuery({
    queryKey: ["pushes", org, projectId],
    queryFn: () => get<{ items: PushLite[] }>(`${o(org)}/projects/${projectId}/pushes`).then((r) => new Map(r.items.map((p) => [p.id, p]))),
    staleTime: 60_000,
  });

export const useServiceEnvs = (org: string, projectId: string) =>
  useQuery({
    queryKey: ["service-envs", org, projectId],
    enabled: !!org && !!projectId,
    queryFn: () => get<{ items: ServiceEnv[] }>(`${o(org)}/projects/${projectId}/service-envs`).then((r) => r.items),
  });

/** Deployments poll while any is still running, so the list updates without a reload. */
export const useDeployments = (org: string, serviceEnvId: string | undefined) =>
  useQuery({
    queryKey: ["deployments", org, serviceEnvId],
    enabled: !!serviceEnvId,
    queryFn: () => get<{ items: Deployment[] }>(`${o(org)}/service-envs/${serviceEnvId}/deployments`).then((r) => r.items),
    refetchInterval: (q) => (q.state.data?.some((d) => d.status === "pending" || d.status === "in_progress") ? 3000 : false),
  });

export const useDeployment = (org: string, id: string) =>
  useQuery({
    queryKey: ["deployment", org, id],
    queryFn: () => get<DeploymentDetail>(`${o(org)}/deployments/${id}`),
    refetchInterval: (q) => (["pending", "in_progress"].includes(q.state.data?.deployment.status ?? "") ? 3000 : false),
  });

export const useBuild = (org: string, id: string | undefined) =>
  useQuery({ queryKey: ["build", org, id], enabled: !!id, queryFn: () => get<Build>(`${o(org)}/builds/${id}`) });

/** What a finished build wrote (one JSON object per line). */
export const useBuildLog = (org: string, buildId: string | undefined, enabled: boolean) =>
  useQuery({
    queryKey: ["build-log", org, buildId],
    enabled: enabled && !!buildId,
    queryFn: async () => parseNdjson<import("./types").BuildLogLine>(await apiText(`${o(org)}/builds/${buildId}/logs`)),
  });

export const useMetrics = (org: string, serviceEnvId: string | undefined, series: string[], rangeSeconds: number) =>
  useQuery({
    queryKey: ["metrics", org, serviceEnvId, series.join(","), rangeSeconds],
    enabled: !!serviceEnvId,
    refetchInterval: 30_000,
    queryFn: () => {
      const to = Math.floor(Date.now() / 1000);
      return get<MetricsResult>(`${o(org)}/service-envs/${serviceEnvId}/metrics${qs({ series: series.join(","), from: to - rangeSeconds, to })}`);
    },
  });

/** Runtime logs: the last `tail` lines, optionally filtered; re-read every 2 s while `live`. */
export const useRuntimeLogs = (org: string, serviceEnvId: string | undefined, opts: { q: string; live: boolean; tail?: number }) =>
  useQuery({
    queryKey: ["runtime-logs", org, serviceEnvId, opts.q, opts.tail ?? 200],
    enabled: !!serviceEnvId,
    refetchInterval: opts.live ? 2000 : false,
    queryFn: async () => {
      const text = await apiText(`${o(org)}/service-envs/${serviceEnvId}/logs${qs({ tail: opts.tail ?? 200, q: opts.q })}`);
      return parseNdjson<RuntimeLogLine>(text).filter((l) => l.data !== undefined);
    },
  });

export function invalidateAll(qc: QueryClient) {
  return qc.invalidateQueries();
}
