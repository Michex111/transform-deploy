import { isNoGitHub } from "@/api/client";
import { NoGitHub } from "@/features/projects/no-github";
import { LoadErrorCard } from "@/components/app/load-error";
import { useEffect, useState } from "react";
import { useNotificationPrefs, useSetNotificationPrefs } from "@/api/account";
import { useProtection, useSetProtection } from "@/api/billing";
import { useProjects } from "@/api/hooks";
import { useInstallations } from "@/api/org";
import type { NotificationKind, Protection } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark } from "@/components/app/logo";
import { Pill } from "@/components/app/pill";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { Button } from "@/components/ui/button";
import { DataTable } from "@/components/ui/data-table";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { problem } from "@/features/service-settings/frame";
import { usePlatformLimits } from "@/api/platform";
import { when } from "@/lib/format";
import { TeamPage } from "./page";

export const PROTECTION_OPTIONS: { value: Protection["mode"]; title: string; description: string }[] = [
  { value: "off", title: "Off", description: "Anyone with the URL can open non-production deployments." },
  { value: "members", title: "Team members only", description: "Visitors sign in with a Transform account that belongs to this team." },
  { value: "password", title: "Password", description: "Visitors enter one shared password." },
];

function ProtectionBody({ org, owner }: { org: string; owner: boolean }) {
  const q = useProtection(org);
  const allowed = usePlatformLimits(org).data?.limits.deployment_protection;
  const set = useSetProtection(org);
  const [mode, setMode] = useState<Protection["mode"]>("off");
  const [password, setPassword] = useState("");
  const [links, setLinks] = useState(true);
  const p = q.data;
  useEffect(() => {
    if (!p) return;
    setMode(p.mode);
    setLinks(p.shareable_links);
    setPassword("");
  }, [p]);
  if (q.isLoadingError) return <LoadErrorCard query={q} what="protection settings" />;
  if (!p) return <Skeleton className="h-64" />;
  const locked = allowed === false;
  const needsPassword = mode === "password" && (!p.password_set || password !== "") && (password.length < 8 || password.length > 64);
  const dirty = mode !== p.mode || links !== p.shareable_links || password !== "";
  return (
    <>
      {locked && <UpsellBanner><b>Deployment protection is part of Pro.</b> <span className="text-muted">Your plan's non-production deployments are public.</span></UpsellBanner>}
      <FormCard title="Protect non-production deployments" description="Staging and preview deployments are not meant for everyone. Production is never protected."
        help={locked ? "Upgrade to turn this on." : owner ? undefined : "Only an owner can change protection."}
        action={{ label: "Save", disabled: !owner || locked || !dirty || needsPassword, pending: set.isPending, onClick: () => set.mutate({ mode, shareable_links: links, ...(mode === "password" && password ? { password } : {}) }, { onSuccess: () => toast.success("Protection saved"), onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
        <div className="grid gap-4">
          <RadioCards label="Protection" value={mode} onChange={(v) => owner && !locked && setMode(v)} options={PROTECTION_OPTIONS} />
          {mode === "password" && (
            <div>
              <div className="mb-1.5 font-medium">{p.password_set ? "New password (leave empty to keep the current one)" : "Password"}</div>
              <Input aria-label="Password" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} wrapperClassName="max-w-sm" />
              {password !== "" && needsPassword && <p role="alert" className="mt-1 text-red">A password has 8 to 64 characters.</p>}
            </div>
          )}
          <div className="flex items-center justify-between gap-4">
            <div><div className="font-medium">Shareable links</div><div className="text-muted">Members can create a link that lets one person in without signing in.</div></div>
            <Switch label="Shareable links" checked={links} disabled={!owner || locked || mode === "off"} onChange={setLinks} />
          </div>
        </div>
      </FormCard>
    </>
  );
}
export function ProtectionPage() {
  return <TeamPage title="Deployment Protection" description="Who can open this team's non-production deployments.">{(c) => <ProtectionBody org={c.org} owner={c.owner} />}</TeamPage>;
}

function GitBody({ org }: { org: string }) {
  const inst = useInstallations(org);
  const projects = useProjects(org);
  if (isNoGitHub(inst.error)) return <NoGitHub />;
  return (
    <>
      <section aria-labelledby="gh-accounts">
        <div className="mb-3 flex items-center justify-between gap-3">
          <h2 id="gh-accounts" className="text-xl font-semibold tracking-[-0.4px]">GitHub accounts</h2>
          {inst.data?.connect_path && <Button asChild variant="secondary"><a href={inst.data.connect_path}>Add GitHub account</a></Button>}
        </div>
        <DataTable query={inst} what="GitHub accounts"
          rows={inst.data?.items ?? []}
          getKey={(i) => i.id}
          loading={inst.isLoading}
          empty={<EmptyState icon={<GitHubMark />} title="No GitHub account connected">Install the GitHub app to import repositories.</EmptyState>}
          columns={[
            { id: "login", header: "Account", cell: (i) => <span className="font-medium">{i.account_login}</span> },
            { id: "type", header: "Type", cell: (i) => <span className="text-muted">{i.account_type}</span> },
            { id: "state", header: "State", cell: (i) => <Pill className={i.state === "active" ? "text-teal" : "text-muted"}><span className="capitalize">{i.state}</span></Pill> },
            { id: "since", header: "Connected", cell: (i) => <span className="text-muted">{when(i.created_at)}</span> },
          ]}
        />
      </section>
      <section aria-labelledby="gh-repos">
        <h2 id="gh-repos" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Connected repositories</h2>
        <DataTable query={projects} what="repositories"
          rows={projects.data ?? []}
          getKey={(p) => p.id}
          loading={projects.isLoading}
          empty={<EmptyState icon={<GitHubMark />} title="No repositories imported">Import one from Projects.</EmptyState>}
          columns={[
            { id: "repo", header: "Repository", cell: (p) => <a href={`https://github.com/${p.full_name}`} target="_blank" rel="noreferrer" className="font-mono text-[13px] hover:underline">{p.full_name}</a> },
            { id: "branch", header: "Default branch", cell: (p) => <span className="font-mono text-[13px]">{p.default_branch}</span> },
          ]}
        />
      </section>
    </>
  );
}
export function GitPage() {
  return <TeamPage title="Git" description="The GitHub accounts and repositories connected to this team.">{(c) => <GitBody org={c.org} />}</TeamPage>;
}

const KINDS: { kind: NotificationKind; title: string; text: string }[] = [
  { kind: "deploy_failed", title: "Deployment failed", text: "A build or deployment of yours did not finish." },
  { kind: "alert_fired", title: "Alert fired", text: "One of the team's alerts crossed its threshold." },
  { kind: "usage_80", title: "Usage at 80%", text: "The team is close to a limit of its plan." },
  { kind: "invite", title: "Invitation", text: "Someone invited you to a team." },
];
function NotificationsBody() {
  const q = useNotificationPrefs();
  const set = useSetNotificationPrefs();
  if (q.isLoadingError) return <LoadErrorCard query={q} what="your preferences" />;
  if (!q.data) return <Skeleton className="h-48" />;
  const prefs = q.data;
  const flip = (kind: NotificationKind, ch: "in_app" | "email", v: boolean) => set.mutate({ ...prefs, [kind]: { ...prefs[kind], [ch]: v } }, { onError: (e) => toast.error(problem(e, "Couldn't save.")) });
  return (
    <div className="overflow-hidden rounded-md bg-surface shadow-card">
      <table className="w-full">
        <thead><tr className="border-b border-line text-left text-muted"><th className="px-4 py-2.5 font-medium">Event</th><th className="w-24 px-2 py-2.5 font-medium">In app</th><th className="w-24 px-2 py-2.5 font-medium">Email</th></tr></thead>
        <tbody>
          {KINDS.map((k) => (
            <tr key={k.kind} className="border-b border-line last:border-0">
              <td className="px-4 py-3"><div className="font-medium">{k.title}</div><div className="text-muted">{k.text}</div></td>
              <td className="px-2"><Switch label={`${k.title}, in app`} checked={prefs[k.kind].in_app} onChange={(v) => flip(k.kind, "in_app", v)} /></td>
              <td className="px-2"><Switch label={`${k.title}, email`} checked={prefs[k.kind].email} onChange={(v) => flip(k.kind, "email", v)} /></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
export function NotificationsPage() {
  return <TeamPage title="My Notifications" description="What reaches you, and where. These are yours alone." min="viewer">{() => <NotificationsBody />}</TeamPage>;
}
