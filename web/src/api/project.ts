import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get, patch, post } from "./client";
import type { CreatedDeployHook, DeployHook, Environment, Project } from "./types";

const p = (org: string, id: string) => `/api/v1/orgs/${encodeURIComponent(org)}/projects/${id}`;

/** Environment and project changes refresh the project, its services and the list of projects. */
function useRefresh(org: string, id: string) {
  const qc = useQueryClient();
  return () => Promise.all([qc.invalidateQueries({ queryKey: ["project", org, id] }), qc.invalidateQueries({ queryKey: ["service-envs", org, id] }), qc.invalidateQueries({ queryKey: ["projects", org] })]);
}

export function useEnvironmentMutations(org: string, projectId: string) {
  const done = useRefresh(org, projectId);
  return {
    create: useMutation({ mutationFn: (b: { name: string; branch: string }) => post<Environment>(`${p(org, projectId)}/environments`, b), onSuccess: done }),
    update: useMutation({ mutationFn: (b: { id: string; name?: string; branch?: string; auto_deploy?: boolean }) => patch<Environment>(`${p(org, projectId)}/environments/${b.id}`, { name: b.name, branch: b.branch, auto_deploy: b.auto_deploy }), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${p(org, projectId)}/environments/${id}`), onSuccess: done }),
  };
}

export function useUpdateProject(org: string, projectId: string) {
  const done = useRefresh(org, projectId);
  return useMutation({ mutationFn: (b: { display_name?: string; commit_checks?: boolean }) => patch<Project>(p(org, projectId), b), onSuccess: done });
}

/** A secret that lets automation past deployment protection: made (and replaced) here, shown once. */
export function useProtectionBypass(org: string, projectId: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["protection", org, projectId] });
  return {
    create: useMutation({ mutationFn: () => post<{ secret: string }>(`${p(org, projectId)}/protection/bypass`), onSuccess: done }),
    revoke: useMutation({ mutationFn: () => del(`${p(org, projectId)}/protection/bypass`), onSuccess: done }),
  };
}

export const useShareableLink = (org: string, projectId: string) =>
  useMutation({ mutationFn: (b: { host: string; hours: number }) => post<{ url: string; expires_at: string }>(`${p(org, projectId)}/protection/links`, b) });

export function useArchiveProject(org: string, projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => del(p(org, projectId)),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["projects", org] }), qc.invalidateQueries({ queryKey: ["gh-repos", org] })]),
  });
}

/** Hooks are visible to developers and up; a lower role gets a 403, so ask only when `enabled`. */
export const useDeployHooks = (org: string, projectId: string, enabled: boolean) =>
  useQuery({ queryKey: ["hooks", org, projectId], enabled: !!org && !!projectId && enabled, retry: false, queryFn: () => get<{ items: DeployHook[] }>(`${p(org, projectId)}/deploy-hooks`).then((r) => r.items) });

export function useHookMutations(org: string, projectId: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["hooks", org, projectId] });
  return {
    create: useMutation({ mutationFn: (b: { name: string; environment: string }) => post<CreatedDeployHook>(`${p(org, projectId)}/deploy-hooks`, b), onSuccess: done }),
    revoke: useMutation({ mutationFn: (id: string) => del(`${p(org, projectId)}/deploy-hooks/${id}`), onSuccess: done }),
  };
}
