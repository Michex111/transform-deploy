import { useQuery, type QueryClient } from "@tanstack/react-query";
import type { LogQuery } from "@/lib/logfilters";
import { resolveWindow } from "@/lib/logfilters";
import { ApiError, apiText, get, qs, setCsrf } from "./client";
import type { Build, DeploymentDetail, Deployment, MetricsResult, Me, Project, ProjectDetail, Push, RuntimeLogLine, ServiceEnv } from "./types";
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

/** Commit messages for push-triggered deployments, keyed by push id. */
export const usePushes = (org: string, projectId: string) =>
  useQuery({
    queryKey: ["pushes", org, projectId],
    queryFn: () => get<{ items: Push[] }>(`${o(org)}/projects/${projectId}/pushes`).then((r) => new Map(r.items.map((p) => [p.id, p]))),
    staleTime: 60_000,
  });

/** The services of a project. Deleted ones are left out unless `includeDeleted` (the settings pages, to offer a restore). */
export const useServiceEnvs = (org: string, projectId: string, includeDeleted = false) =>
  useQuery({
    queryKey: ["service-envs", org, projectId, includeDeleted],
    enabled: !!org && !!projectId,
    queryFn: () => get<{ items: ServiceEnv[] }>(`${o(org)}/projects/${projectId}/service-envs${includeDeleted ? "?include_deleted=true" : ""}`).then((r) => r.items),
  });

/** Deployments poll while any is still running, so the list updates without a reload. */
export const useDeployments = (org: string, serviceEnvId: string | undefined, limit?: number) =>
  useQuery({
    queryKey: ["deployments", org, serviceEnvId, ...(limit ? [limit] : [])],
    enabled: !!serviceEnvId,
    // Keeps what is on screen while a longer page is fetched.
    placeholderData: limit ? (prev: Deployment[] | undefined) => prev : undefined,
    queryFn: () => get<{ items: Deployment[] }>(`${o(org)}/service-envs/${serviceEnvId}/deployments${limit ? `?limit=${limit}` : ""}`).then((r) => r.items),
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

export const useMetrics = (org: string, serviceEnvId: string | undefined, series: string[], rangeSeconds: number, instance?: number) =>
  useQuery({
    queryKey: ["metrics", org, serviceEnvId, series.join(","), rangeSeconds, instance ?? null],
    enabled: !!serviceEnvId,
    refetchInterval: 30_000,
    queryFn: () => {
      const to = Math.floor(Date.now() / 1000);
      return get<MetricsResult>(`${o(org)}/service-envs/${serviceEnvId}/metrics${qs({ series: series.join(","), from: to - rangeSeconds, to, instance })}`);
    },
  });

/** How many stored lines one read returns. */
export const LOG_PAGE = 200;

/** Read runtime logs once: the last `tail` matching lines, within the window, as NDJSON lines. */
export async function fetchRuntimeLogs(org: string, serviceEnvId: string, f: LogQuery, extra: { until?: number; tail?: number } = {}): Promise<RuntimeLogLine[]> {
  const w = resolveWindow(f);
  const text = await apiText(`${o(org)}/service-envs/${serviceEnvId}/logs${qs({ tail: extra.tail ?? LOG_PAGE, q: f.q, instance: f.instance, deployment_id: f.deploymentId, since: w.since, until: extra.until ?? w.until })}`);
  return parseNdjson<RuntimeLogLine>(text).filter((l) => l.data !== undefined);
}

/** Runtime logs: the newest lines that match the server-side filters. Following live and paging back are the page's job. */
export const useRuntimeLogs = (org: string, serviceEnvId: string | undefined, f: LogQuery) =>
  useQuery({
    queryKey: ["runtime-logs", org, serviceEnvId, f],
    enabled: !!serviceEnvId,
    queryFn: () => fetchRuntimeLogs(org, serviceEnvId!, f),
  });

export function invalidateAll(qc: QueryClient) {
  return qc.invalidateQueries();
}
