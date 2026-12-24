import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import type { LogQuery } from "@/lib/logfilters";
import { resolveWindow } from "@/lib/logfilters";
import { ApiError, apiText, get, qs, setCsrf } from "./client";
import type { Build, DeploymentDetail, Deployment, MetricsResult, Me, Project, ProjectDetail, Push, RuntimeLogLine, ServiceEnv } from "./types";
import { isMoving, pendingReleases, wantsBuilds, type PendingRelease } from "@/lib/releases";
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

const pushesQuery = (org: string, projectId: string) => ({
  queryKey: ["pushes", org, projectId],
  queryFn: () => get<{ items: Push[] }>(`${o(org)}/projects/${projectId}/pushes`).then((r) => new Map(r.items.map((p) => [p.id, p]))),
});

/** Commit messages for push-triggered deployments, keyed by push id. */
export const usePushes = (org: string, projectId: string) => useQuery({ ...pushesQuery(org, projectId), enabled: !!projectId, staleTime: 60_000 });

/** How often a page that shows deploys asks again: often while one is on its way, else now and then (a teammate may push). */
export const DEPLOY_POLL = { moving: 2_000, idle: 10_000 };

/**
 * What a service has on its way that is not a deployment yet (see lib/releases), kept current: the project's pushes are
 * asked for again and again, and the service's builds whenever a push started one that no deployment has.
 */
export function usePendingReleases(org: string, projectId: string, se: ServiceEnv | undefined, branch: string | undefined, deployments: Deployment[] | undefined): PendingRelease[] {
  const compute = (pushes: Map<string, Push> | undefined, builds: Build[] | undefined) => (se && branch && deployments && pushes ? pendingReleases([...pushes.values()], builds ?? [], deployments, se, branch) : []);
  const qc = useQueryClient();
  const buildsKey = ["builds", org, se?.service_id];
  const moving = () => compute(qc.getQueryData(["pushes", org, projectId]), qc.getQueryData(buildsKey)).some(isMoving);
  const pushes = useQuery({ ...pushesQuery(org, projectId), enabled: !!projectId && !!se, refetchInterval: () => (moving() ? DEPLOY_POLL.moving : DEPLOY_POLL.idle) }).data;
  const wanted = !!se && !!deployments && !!pushes && wantsBuilds([...pushes.values()], deployments, se);
  const builds = useQuery({
    queryKey: buildsKey,
    enabled: wanted,
    queryFn: () => get<{ items: Build[] }>(`${o(org)}/services/${se!.service_id}/builds`).then((r) => r.items),
    refetchInterval: () => (moving() ? DEPLOY_POLL.moving : DEPLOY_POLL.idle),
  }).data;
  const list = compute(pushes, builds);
  // One that was on its way and is not any more has become a deployment (or ended): fetch the deployments at once.
  const key = list.filter(isMoving).map((r) => r.id).join();
  const before = useRef(key);
  useEffect(() => {
    if (before.current && before.current !== key) {
      void qc.invalidateQueries({ queryKey: ["deployments", org] });
      void qc.invalidateQueries({ queryKey: ["service-envs", org] });
    }
    before.current = key;
  }, [key, org, qc]);
  return list;
}

/** The services of a project. Deleted ones are left out unless `includeDeleted` (the settings pages, to offer a restore). */
export const useServiceEnvs = (org: string, projectId: string, includeDeleted = false) =>
  useQuery({
    queryKey: ["service-envs", org, projectId, includeDeleted],
    enabled: !!org && !!projectId,
    queryFn: () => get<{ items: ServiceEnv[] }>(`${o(org)}/projects/${projectId}/service-envs${includeDeleted ? "?include_deleted=true" : ""}`).then((r) => r.items),
  });

/** Deployments poll: quickly while any is still running, else now and then, so a list updates without a reload. */
export const useDeployments = (org: string, serviceEnvId: string | undefined, limit?: number) =>
  useQuery({
    queryKey: ["deployments", org, serviceEnvId, ...(limit ? [limit] : [])],
    enabled: !!serviceEnvId,
    // Keeps what is on screen while a longer page is fetched.
    placeholderData: limit ? (prev: Deployment[] | undefined) => prev : undefined,
    queryFn: () => get<{ items: Deployment[] }>(`${o(org)}/service-envs/${serviceEnvId}/deployments${limit ? `?limit=${limit}` : ""}`).then((r) => r.items),
    refetchInterval: (q) => (q.state.data?.some((d) => d.status === "pending" || d.status === "in_progress") ? DEPLOY_POLL.moving : DEPLOY_POLL.idle),
  });

export const useDeployment = (org: string, id: string) =>
  useQuery({
    queryKey: ["deployment", org, id],
    queryFn: () => get<DeploymentDetail>(`${o(org)}/deployments/${id}`),
    refetchInterval: (q) => (["pending", "in_progress"].includes(q.state.data?.deployment.status ?? "") ? 3000 : false),
  });

export const useBuild = (org: string, id: string | undefined) =>
  useQuery({
    queryKey: ["build", org, id],
    enabled: !!id,
    queryFn: () => get<Build>(`${o(org)}/builds/${id}`),
    refetchInterval: (q) => (["queued", "running"].includes(q.state.data?.status ?? "") ? 3000 : false),
  });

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
