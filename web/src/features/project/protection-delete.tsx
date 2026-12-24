import { useQueries } from "@tanstack/react-query";
import { get } from "@/api/client";
import { useProtectionBypass, useShareableLink } from "@/api/project";
import type { Domain } from "@/api/types";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { toastError } from "@/lib/toast-error";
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

/** Addresses let through without asking, the secret for automation, and links for people outside the team. */
export function ProtectionExceptions({ org, projectId, admin }: { org: string; projectId: string; admin: boolean }) {
  const q = useProjectProtection(org, projectId, admin);
  const set = useSetProjectProtection(org, projectId);
  const bypass = useProtectionBypass(org, projectId);
  const link = useShareableLink(org, projectId);
  const envs = useServiceEnvs(org, projectId).data ?? [];
  // Only deployments outside production are protected, so only their names need a link.
  const previews = envs.filter((e) => e.environment_name !== "production");
  const domains = useQueries({ queries: previews.map((e) => ({ queryKey: ["domains", org, e.id], queryFn: () => get<{ items: Domain[] }>(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${e.id}/domains`).then((r) => r.items) })) });
  const hosts = domains.flatMap((d) => d.data ?? []).filter((d) => d.verified).map((d) => d.hostname);
  const [ips, setIps] = useState<string>();
  const [host, setHost] = useState("");
  const [hours, setHours] = useState("24");
  const [secret, setSecret] = useState<string>();
  const [made, setMade] = useState<string>();
  const p = q.data;
  if (!admin || !p) return null;
  const current = (p.trusted_ips ?? []).join("\n");
  const list = ips ?? current;
  const target = host || hosts[0] || "";
  return (
    <>
      <FormCard title="Trusted Addresses" description="Visitors from these addresses or ranges are let through without asking. One per line, like 203.0.113.7 or 10.0.0.0/8." help="Up to 20."
        action={{ label: "Save", disabled: list.trim() === current.trim(), pending: set.isPending, onClick: () => set.mutate({ mode: p.mode, trusted_ips: list.split(/[\s,]+/).filter(Boolean) }, { onSuccess: () => { setIps(undefined); toast.success("Trusted addresses saved"); }, onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
        <textarea aria-label="Trusted addresses" rows={3} value={list} onChange={(e) => setIps(e.target.value)} className="w-full max-w-sm rounded-md bg-surface p-3 font-mono text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)] outline-none" />
      </FormCard>
      <FormCard title="Automation Bypass" description="CI and monitors send this secret in the X-Transform-Protection-Bypass header to reach protected deployments." help={p.bypass_set ? "A secret is set. Making a new one stops the old one working." : "No secret yet."}
        action={{ label: p.bypass_set ? "Replace Secret" : "Create Secret", pending: bypass.create.isPending, onClick: () => bypass.create.mutate(undefined, { onSuccess: (r) => setSecret(r.secret), onError: toastError }) }}>
        {secret && (
          <div className="rounded-md bg-amber/10 p-3">
            <p className="text-amber">Copy it now. It is not shown again.</p>
            <div className="mt-2 flex items-center gap-2"><code aria-label="Bypass secret" className="min-w-0 flex-1 break-all font-mono text-[13px]">{secret}</code><CopyButton value={secret} label="Copy bypass secret" /></div>
          </div>
        )}
        {p.bypass_set && <Button variant="secondary" size="sm" className={secret ? "mt-3" : undefined} disabled={bypass.revoke.isPending} onClick={() => bypass.revoke.mutate(undefined, { onSuccess: () => { setSecret(undefined); toast.success("Secret revoked"); }, onError: toastError })}>Revoke</Button>}
      </FormCard>
      <FormCard title="Shareable Link" description="Give someone outside the team access to one protected deployment for a while." help={hosts.length ? "Turning the team's shareable links off stops every link." : "Deploy an environment other than production first."}
        action={{ label: "Create Link", disabled: !target, pending: link.isPending, onClick: () => link.mutate({ host: target, hours: Number(hours) }, { onSuccess: (r) => setMade(r.url), onError: toastError }) }}>
        {hosts.length > 0 && (
          <div className="flex flex-wrap gap-2">
            <Select label="Deployment address" value={target} onChange={setHost} options={hosts.map((h) => ({ value: h, label: h }))} className="min-w-60 justify-between" />
            <Select label="Link lasts" value={hours} onChange={setHours} options={[{ value: "1", label: "1 hour" }, { value: "24", label: "1 day" }, { value: "168", label: "7 days" }, { value: "720", label: "30 days" }]} />
          </div>
        )}
        {made && <div className="mt-3 flex items-center gap-2"><code aria-label="Shareable link" className="min-w-0 flex-1 break-all font-mono text-[13px]">{made}</code><CopyButton value={made} label="Copy link" /></div>}
      </FormCard>
    </>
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
