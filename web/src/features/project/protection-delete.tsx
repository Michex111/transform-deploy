import { useRouter } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { useDeleteProject, useProjectProtection, useSetProjectProtection } from "@/api/billing";
import { usePlatformLimits } from "@/api/platform";
import type { ProjectProtection } from "@/api/types";
import { useServiceEnvs } from "@/api/hooks";
import { ConfirmDialog } from "@/components/ui/confirm";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { toast } from "@/components/ui/toaster";
import { problem } from "@/features/service-settings/frame";
import { paths } from "@/lib/paths";

const MODES: { value: ProjectProtection["mode"]; label: string }[] = [
  { value: "inherit", label: "Follow the team" },
  { value: "off", label: "Off" },
  { value: "members", label: "Team members only" },
  { value: "password", label: "Password" },
];

/** A project can follow the team's protection of non-production deployments or set its own. */
export function ProjectProtectionCard({ org, projectId, admin }: { org: string; projectId: string; admin: boolean }) {
  const q = useProjectProtection(org, projectId, admin);
  const allowed = usePlatformLimits(org).data?.limits.deployment_protection;
  const set = useSetProjectProtection(org, projectId);
  const [mode, setMode] = useState<ProjectProtection["mode"]>("inherit");
  const [password, setPassword] = useState("");
  const p = q.data;
  useEffect(() => { if (p) { setMode(p.mode); setPassword(""); } }, [p]);
  if (!admin || !p) return null;
  const locked = allowed === false;
  const needsPw = mode === "password" && (!p.password_set || password !== "") && (password.length < 8 || password.length > 64);
  return (
    <FormCard title="Deployment Protection" description="Who can open this project's non-production deployments." help={locked ? "Deployment protection is part of Pro." : "Production is never protected."}
      action={{ label: "Save", disabled: locked || needsPw || (mode === p.mode && password === ""), pending: set.isPending, onClick: () => set.mutate({ mode, ...(mode === "password" && password ? { password } : {}) }, { onSuccess: () => toast.success("Protection saved"), onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
      <div className="grid gap-3">
        <Select label="Protection" value={mode} onChange={setMode} options={MODES} className="w-60 justify-between" />
        {mode === "password" && <Input aria-label="Password" type="password" autoComplete="new-password" placeholder={p.password_set ? "Leave empty to keep the current password" : "8 to 64 characters"} value={password} onChange={(e) => setPassword(e.target.value)} wrapperClassName="max-w-sm" />}
      </div>
    </FormCard>
  );
}

/** Delete: everything the project has goes, and the confirmation says what that is. */
export function DeleteProjectCard({ org, projectId, name, admin }: { org: string; projectId: string; name: string; admin: boolean }) {
  const router = useRouter();
  const del = useDeleteProject(org, projectId);
  const envs = useServiceEnvs(org, projectId, true).data ?? [];
  const [asking, setAsking] = useState(false);
  const services = [...new Set(envs.map((e) => e.service_name))];
  return (
    <>
      <FormCard tone="danger" title="Delete Project" description="Permanently delete this project: its services, deployments, builds, environment variables, domains and logs. Archiving keeps the history; this does not."
        help={admin ? "This cannot be undone." : "Only admins can delete a project."} action={{ label: "Delete Project", disabled: !admin, onClick: () => setAsking(true) }} />
      <ConfirmDialog open={asking} onOpenChange={setAsking} tone="danger" title={`Delete ${name}?`} requireText={name} confirmLabel="Delete Project"
        description={services.length ? `This also deletes ${services.length} service${services.length === 1 ? "" : "s"}: ${services.join(", ")}, with every environment and domain.` : "It has no services. Its history is deleted too."}
        onConfirm={() => del.mutateAsync(name).then(() => { toast.success(`Deleted ${name}`); router.history.push(paths.org(org)); })} />
    </>
  );
}
