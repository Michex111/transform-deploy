import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { post } from "@/api/client";
import { useServiceEnvs } from "@/api/hooks";
import { useUpdateProject } from "@/api/project";
import type { Project } from "@/api/types";
import { ConfirmDialog } from "@/components/ui/confirm";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { atLeast, useRole } from "@/lib/roles";
import { toastError } from "@/lib/toast-error";

interface Props {
  org: string;
  projectId: string;
  project: Project;
  admin: boolean;
}

export function NameCard({ org, projectId, project, admin }: Props) {
  const update = useUpdateProject(org, projectId);
  const [name, setName] = useState<string>();
  const saved = project.display_name ?? "";
  const value = name ?? saved;
  return (
    <FormCard title="Project Name" description="What the dashboard calls this project. Leave it empty to use the repository's name." help={admin ? "Up to 64 characters." : "Only admins can rename a project."}
      action={{ label: "Save", disabled: !admin || value.trim() === saved, pending: update.isPending, onClick: () => update.mutate({ display_name: value }, { onSuccess: () => { setName(undefined); toast.success("Name saved"); }, onError: toastError }) }}>
      <Input aria-label="Project name" value={value} maxLength={64} readOnly={!admin} placeholder={project.full_name.split("/")[1]} onChange={(e) => setName(e.target.value)} wrapperClassName="max-w-sm" />
    </FormCard>
  );
}

export function GitCard({ org, projectId, project, admin }: Props) {
  const update = useUpdateProject(org, projectId);
  const on = project.commit_checks ?? true;
  return (
    <FormCard title="Commit Status" description="Report on each pushed commit what was built, redeployed or skipped, as a check on GitHub.">
      <label className="flex items-center gap-3">
        <Switch label="Post a check on each commit" checked={on} disabled={!admin || update.isPending} onChange={(v) => update.mutate({ commit_checks: v }, { onSuccess: () => toast.success(v ? "Commits get a check again" : "Commits no longer get a check"), onError: toastError })} />
        Post a check on each commit
      </label>
    </FormCard>
  );
}

/** Pause stops every service of the project; nothing is deleted. Each is suspended (or resumed) in turn. */
export function PauseCard({ org, projectId }: { org: string; projectId: string }) {
  const developer = atLeast(useRole(org), "developer");
  const qc = useQueryClient();
  const envs = (useServiceEnvs(org, projectId).data ?? []).filter((e) => !e.deleted);
  const paused = envs.length > 0 && envs.every((e) => e.suspended);
  const [asking, setAsking] = useState(false);
  const run = useMutation({
    mutationFn: async (action: "suspend" | "resume") => {
      for (const e of envs.filter((x) => !!x.suspended !== (action === "suspend"))) await post(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${e.id}/${action}`);
    },
    onSettled: () => Promise.all(["service-envs", "project", "instances", "events", "daemons"].map((k) => qc.invalidateQueries({ queryKey: [k, org] }))),
  });
  return (
    <>
      <FormCard tone="warning" title={paused ? "Resume Project" : "Pause Project"} description={paused ? "Every service is stopped. Resuming starts each with the release it was running." : "Stop every service of this project. Their addresses answer 503 until you resume. Nothing is deleted."}
        help={developer ? undefined : "This needs the developer role."}
        action={{ label: paused ? "Resume Project" : "Pause Project", disabled: !developer || !envs.length, pending: run.isPending, onClick: () => (paused ? run.mutate("resume", { onSuccess: () => toast.success("Project resumed"), onError: toastError }) : setAsking(true)) }} />
      <ConfirmDialog open={asking} onOpenChange={setAsking} title="Pause this project?" description={`${envs.length} service environment${envs.length === 1 ? "" : "s"} stop answering until resumed.`} confirmLabel="Pause"
        onConfirm={() => run.mutateAsync("suspend").then(() => void toast.success("Project paused"))} />
    </>
  );
}
