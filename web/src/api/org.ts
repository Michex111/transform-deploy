import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get, patch, post } from "./client";
import type { ApiEvent, ConnectInfo, AuditEntry, DeployProjectRequest, DeployProjectResponse, Domain, EnvState, GitHubInstallationList, GitHubRepo, GitHubRepoConfig, ImportedProject, Member, PlanState, Plan, Role } from "./types";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;
const q = (pairs: [string, string | number | undefined][]) => {
  const u = new URLSearchParams();
  for (const [k, v] of pairs) if (v !== undefined && v !== "") u.append(k, String(v));
  const s = u.toString();
  return s ? `?${s}` : "";
};

// -- members ---------------------------------------------------------------------------------------------------------

export const useMembers = (org: string) =>
  useQuery({ queryKey: ["members", org], enabled: !!org, queryFn: () => get<{ items: Member[] }>(`${o(org)}/members`).then((r) => r.items) });

/** Mutations refresh the member list; the caller shows the toast and handles the error (a problem with a `detail`). */
export function useMemberMutations(org: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["members", org] });
  return {
    add: useMutation({ mutationFn: (b: { email: string; role: Role }) => post<Member>(`${o(org)}/members`, b), onSuccess: done }),
    setRole: useMutation({ mutationFn: (b: { userId: string; role: Role }) => patch<Member>(`${o(org)}/members/${b.userId}`, { role: b.role }), onSuccess: done }),
    remove: useMutation({ mutationFn: (userId: string) => del(`${o(org)}/members/${userId}`), onSuccess: done }),
  };
}

// -- GitHub import ---------------------------------------------------------------------------------------------------

export const useInstallations = (org: string, enabled = true) =>
  useQuery({ queryKey: ["gh-installations", org], enabled: !!org && enabled, queryFn: () => get<GitHubInstallationList>(`${o(org)}/github/installations`) });

export const useRepos = (org: string, installationId: string | undefined) =>
  useQuery({
    queryKey: ["gh-repos", org, installationId],
    enabled: !!installationId,
    queryFn: () => get<{ items: GitHubRepo[] }>(`${o(org)}/github/installations/${installationId}/repos`).then((r) => r.items),
  });

/** The services a repository's configuration file declares, read before importing it. */
export const useRepoConfig = (org: string, installationId: string | undefined, repoId: number | undefined, path: string) =>
  useQuery({
    queryKey: ["gh-config", org, installationId, repoId, path],
    enabled: !!installationId && !!repoId && !!path,
    queryFn: () => get<GitHubRepoConfig>(`${o(org)}/github/installations/${installationId}/repos/${repoId}/config?path=${encodeURIComponent(path)}`),
  });

export function useImportProject(org: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { installation_id: string; repo_id: number; config_path?: string }) => post<ImportedProject>(`${o(org)}/projects`, b),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["projects", org] }), qc.invalidateQueries({ queryKey: ["gh-repos", org] })]),
  });
}

// -- events, plan, audit ----------------------------------------------------------------------------------------------

/** The org timeline, newest first, a page at a time. `kinds` narrows it (the parameter repeats). */
export const useEvents = (org: string, kinds: string[], project?: string, serviceEnv?: string, actor?: string, from?: string) =>
  useInfiniteQuery({
    queryKey: ["events", org, kinds.join(","), project ?? "", serviceEnv ?? "", actor ?? "", from ?? ""],
    enabled: !!org,
    initialPageParam: "",
    queryFn: ({ pageParam }) => get<{ items: ApiEvent[]; next_cursor?: string | null }>(`${o(org)}/events${q([["limit", 50], ["cursor", pageParam], ["project", project], ["service_env", serviceEnv], ["actor", actor], ["from", from], ...kinds.map((k): [string, string] => ["kind", k])])}`),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });

export const useOrgPlan = (org: string) => useQuery({ queryKey: ["plan", org], enabled: !!org, queryFn: () => get<PlanState>(`${o(org)}/plan`) });
export const usePlans = () => useQuery({ queryKey: ["plans"], queryFn: () => get<{ items: Plan[] }>("/api/v1/plans").then((r) => r.items), staleTime: 300_000 });

export const useAudit = (org: string, enabled: boolean) =>
  useInfiniteQuery({
    queryKey: ["audit", org],
    enabled: !!org && enabled,
    initialPageParam: "",
    queryFn: ({ pageParam }) => get<{ items: AuditEntry[]; next_cursor?: string | null }>(`${o(org)}/audit${q([["limit", 50], ["cursor", pageParam]])}`),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });

// -- domains (read-only for now; the domains page comes with the service console) ----------------------------------

export const useDomains = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["domains", org, serviceEnvId], enabled: !!serviceEnvId, queryFn: () => get<{ items: Domain[] }>(`${o(org)}/service-envs/${serviceEnvId}/domains`).then((r) => r.items) });

// -- usage -----------------------------------------------------------------------------------------------------------

/**
 * What the organization uses today, to meter against the plan's limits. The control plane does not serve this yet:
 * the contract the dashboard expects is in web/API_REQUESTS.md. Until then the request fails and the Usage page shows
 * the limits without meters (`retry: false` so that it settles at once).
 */
export interface OrgUsage {
  services: number;
  instances: number;
  /** Custom domains (the platform's own names don't count). */
  domains: number;
  builds_today: number;
  concurrent_builds: number;
  /** The biggest single disk; the plan caps one disk's size, not the total. */
  largest_disk_bytes: number;
  as_of: string;
}
export const useOrgUsage = (org: string) =>
  useQuery({ queryKey: ["usage", org], enabled: !!org, retry: false, staleTime: 30_000, queryFn: () => get<OrgUsage>(`${o(org)}/usage`) });

// -- Create New: deploy, domains, environment variables ---------------------------------------------------------------

export function useDeployProject(org: string, projectId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: DeployProjectRequest) => post<DeployProjectResponse>(`${o(org)}/projects/${projectId}/deploy`, b),
    // What exists right away is the push; its builds and deployments follow (usePendingReleases watches for them).
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["pushes", org, projectId] }), qc.invalidateQueries({ queryKey: ["deployments", org] })]),
  });
}

export const useEnv = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["env", org, serviceEnvId], enabled: !!serviceEnvId, queryFn: () => get<EnvState>(`${o(org)}/service-envs/${serviceEnvId}/env`) });

export function useSetEnv(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { set?: { key: string; value: string; secret: boolean }[]; unset?: string[] }) => patch<EnvState>(`${o(org)}/service-envs/${serviceEnvId}/env`, b),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["env", org, serviceEnvId] }), qc.invalidateQueries({ queryKey: ["deployments"] }), qc.invalidateQueries({ queryKey: ["events", org] }), qc.invalidateQueries({ queryKey: ["env-warnings", org] })]),
  });
}

/** How to reach a service and work with it: its address, port, domains with pending DNS records, deploy hooks and commands. */
export const useConnect = (org: string, serviceEnvId: string | undefined) =>
  useQuery({ queryKey: ["connect", org, serviceEnvId], enabled: !!serviceEnvId, queryFn: () => get<ConnectInfo>(`${o(org)}/service-envs/${serviceEnvId}/connect`) });

export function useDomainMutations(org: string, serviceEnvId: string | undefined) {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["domains", org] }), qc.invalidateQueries({ queryKey: ["connect", org] })]);
  return {
    create: useMutation({ mutationFn: (hostname: string) => post<Domain>(`${o(org)}/service-envs/${serviceEnvId}/domains`, { hostname }), onSuccess: done }),
    verify: useMutation({ mutationFn: (id: string) => post<Domain>(`${o(org)}/domains/${id}/verify`), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${o(org)}/domains/${id}`), onSuccess: done }),
  };
}
