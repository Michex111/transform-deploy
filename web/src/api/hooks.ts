import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, query, setCsrfToken } from "./client";
import type {
  Deployment,
  GitHubInstallation,
  GitHubRepo,
  Host,
  Me,
  OrgMembership,
  PlanState,
  Project,
  ProjectDetail,
  Push,
  ServiceEnv,
  TimelineEvent,
} from "./types";

/** Query keys in one place, so invalidation cannot miss a key by typo. */
export const keys = {
  me: ["me"] as const,
  orgs: ["orgs"] as const,
  plan: (org: string) => ["org", org, "plan"] as const,
  projects: (org: string) => ["org", org, "projects"] as const,
  project: (org: string, id: string) => ["org", org, "project", id] as const,
  pushes: (org: string, id: string) => ["org", org, "project", id, "pushes"] as const,
  serviceEnvs: (org: string, project: string) => ["org", org, "project", project, "service-envs"] as const,
  serviceEnv: (org: string, id: string) => ["org", org, "service-env", id] as const,
  deployments: (org: string, id: string) => ["org", org, "service-env", id, "deployments"] as const,
  events: (org: string, filter: unknown) => ["org", org, "events", filter] as const,
  installations: (org: string) => ["org", org, "installations"] as const,
  repos: (org: string, installation: string) => ["org", org, "installation", installation, "repos"] as const,
  hosts: ["hosts"] as const,
};

export function useMe() {
  return useQuery({
    queryKey: keys.me,
    queryFn: async () => {
      const me = await api.get<Me>("/me");
      setCsrfToken(me.csrf_token);
      return me;
    },
    retry: false,
    staleTime: 60_000,
  });
}

export function useOrgs() {
  return useQuery({ queryKey: keys.orgs, queryFn: async () => (await api.get<{ items: OrgMembership[] }>("/orgs")).items });
}

export function useCreateOrg() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { slug: string; name: string }) => api.post<OrgMembership>("/orgs", v),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: keys.orgs }), qc.invalidateQueries({ queryKey: keys.me })]),
  });
}

export function usePlan(org: string | undefined) {
  return useQuery({
    queryKey: keys.plan(org ?? ""),
    queryFn: () => api.get<PlanState>(`/orgs/${org}/plan`),
    enabled: !!org,
    staleTime: 30_000,
  });
}

export function useProjects(org: string) {
  return useQuery({
    queryKey: keys.projects(org),
    queryFn: async () => (await api.get<{ items: Project[] }>(`/orgs/${org}/projects`)).items,
  });
}

export function useProject(org: string, id: string) {
  return useQuery({ queryKey: keys.project(org, id), queryFn: () => api.get<ProjectDetail>(`/orgs/${org}/projects/${id}`) });
}

export function usePushes(org: string, project: string) {
  return useQuery({
    queryKey: keys.pushes(org, project),
    queryFn: async () => (await api.get<{ items: Push[] }>(`/orgs/${org}/projects/${project}/pushes?limit=30`)).items,
    refetchInterval: 15_000,
  });
}

export function useServiceEnvs(org: string, project: string) {
  return useQuery({
    queryKey: keys.serviceEnvs(org, project),
    queryFn: async () => (await api.get<{ items: ServiceEnv[] }>(`/orgs/${org}/projects/${project}/service-envs`)).items,
  });
}

export function useServiceEnv(org: string, id: string) {
  return useQuery({ queryKey: keys.serviceEnv(org, id), queryFn: () => api.get<ServiceEnv>(`/orgs/${org}/service-envs/${id}`) });
}

export function useDeployments(org: string, serviceEnv: string) {
  return useQuery({
    queryKey: keys.deployments(org, serviceEnv),
    queryFn: async () => (await api.get<{ items: Deployment[] }>(`/orgs/${org}/service-envs/${serviceEnv}/deployments?limit=50`)).items,
  });
}

export interface EventFilter {
  project?: string;
  serviceEnv?: string;
  kinds?: string[];
}

export function eventsPath(org: string, f: EventFilter, extra: Record<string, string | number | undefined> = {}) {
  return `/orgs/${org}/events${query({ project: f.project, service_env: f.serviceEnv, kind: f.kinds, ...extra })}`;
}

export function useEvents(org: string, filter: EventFilter) {
  return useQuery({
    queryKey: keys.events(org, filter),
    queryFn: async () => (await api.get<{ items: TimelineEvent[] }>(eventsPath(org, filter, { limit: 100 }))).items,
  });
}

export function useInstallations(org: string) {
  return useQuery({
    queryKey: keys.installations(org),
    queryFn: () => api.get<{ items: GitHubInstallation[]; connect_path: string }>(`/orgs/${org}/github/installations`),
  });
}

export function useRepos(org: string, installation: string | undefined) {
  return useQuery({
    queryKey: keys.repos(org, installation ?? ""),
    queryFn: async () => (await api.get<{ items: GitHubRepo[] }>(`/orgs/${org}/github/installations/${installation}/repos`)).items,
    enabled: !!installation,
  });
}

export function useImportProject(org: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { installation_id: string; repo_id: number }) => api.post<{ project: Project }>(`/orgs/${org}/projects`, v),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.projects(org) }),
  });
}

export function useHosts(enabled: boolean) {
  return useQuery({
    queryKey: keys.hosts,
    queryFn: async () => (await api.get<{ items: Host[] }>("/hosts")).items,
    enabled,
    refetchInterval: 10_000,
  });
}

export function useSignOut() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.delete<void>("/session"),
    onSuccess: () => {
      setCsrfToken(undefined);
      qc.clear();
      window.location.assign("/");
    },
  });
}
