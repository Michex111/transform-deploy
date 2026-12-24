import { useEffect, useState } from "react";
import { useProject, useProjects, useServiceEnvs } from "@/api/hooks";
import type { ServiceEnv } from "@/api/types";
import { Field } from "@/components/ui/field";
import { Select } from "@/components/ui/select";
import { serviceEnvLabel } from "@/lib/useServiceEnv";

/**
 * "Where does this go?" for a create sheet: a project, and inside it a service environment (or just an environment).
 * Starts from the page the person is on, else the first project.
 */
export function useScope(org: string, initial: { projectId?: string; se?: string }, only?: ServiceEnv["service_type"]) {
  const projects = useProjects(org).data ?? [];
  const [projectId, setProjectId] = useState(initial.projectId);
  const [seId, setSeId] = useState(initial.se);
  useEffect(() => {
    if (!projectId && projects[0]) setProjectId(projects[0].id);
  }, [projects, projectId]);
  const envs = (useServiceEnvs(org, projectId ?? "").data ?? []).filter((e) => !only || e.service_type === only);
  useEffect(() => {
    if (envs.length && !envs.some((e) => e.id === seId)) setSeId(envs[0]!.id);
  }, [envs, seId]);
  const detail = useProject(org, projectId ?? "").data;
  return { projects, projectId, setProjectId, envs, seId, setSeId, env: envs.find((e) => e.id === seId), environments: detail?.environments ?? [] };
}
export type Scope = ReturnType<typeof useScope>;

export function ProjectField({ scope }: { scope: Scope }) {
  return (
    <Field label="Project">
      <Select label="Project" value={scope.projectId} onChange={scope.setProjectId} className="w-full justify-between" options={scope.projects.map((p) => ({ value: p.id, label: p.full_name }))} />
    </Field>
  );
}

export function ServiceField({ scope }: { scope: Scope }) {
  return (
    <Field label="Service" hint={scope.envs.length === 0 ? "This project has no services yet." : undefined}>
      <Select label="Service" value={scope.seId} onChange={scope.setSeId} className="w-full justify-between" options={scope.envs.map((e) => ({ value: e.id, label: serviceEnvLabel(e), hint: e.service_type }))} />
    </Field>
  );
}
