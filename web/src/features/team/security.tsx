import { Trash2 } from "lucide-react";
import { useState } from "react";
import { useSecurity, useSecurityMutations } from "@/api/security";
import type { Security, TeamToken } from "@/api/types";
import { LoadErrorCard } from "@/components/app/load-error";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { FormCard } from "@/components/ui/form-card";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { when } from "@/lib/format";
import { toastError } from "@/lib/toast-error";
import { TeamPage } from "./page";

function Body({ org, owner }: { org: string; owner: boolean }) {
  const q = useSecurity(org);
  const m = useSecurityMutations(org);
  const [revoking, setRevoking] = useState(false);
  const [removing, setRemoving] = useState<TeamToken>();
  if (q.isLoadingError) return <LoadErrorCard query={q} what="security settings" />;
  const s: Security | undefined = q.data;
  if (!s) return <Skeleton className="h-64" />;
  return (
    <>
      <FormCard title="Require Verified Commits" description="Only commits whose signature GitHub could verify are built and deployed." help={owner ? "Deploying an earlier build by hand is not affected." : "Only an owner can change this."}>
        <label className="flex items-center gap-3">
          <Switch label="Require verified commits" checked={s.require_verified_commits} disabled={!owner || m.update.isPending} onChange={(v) => m.update.mutate({ require_verified_commits: v }, { onSuccess: () => toast.success(v ? "Unsigned commits are now refused" : "Unsigned commits are deployed again"), onError: toastError })} />
          Require a verified signature
        </label>
      </FormCard>
      <section aria-label="Access tokens" className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-xl font-semibold tracking-[-0.4px]">Access tokens</h2>
            <p className="text-muted">Personal access tokens that can act in this team.{s.tokens_revoked_at ? ` Tokens made before ${new Date(s.tokens_revoked_at).toLocaleString()} no longer can.` : ""}</p>
          </div>
          <Button variant="danger" disabled={!owner || !s.tokens.length} onClick={() => setRevoking(true)}>Revoke All</Button>
        </div>
        <DataTable<TeamToken>
          rows={s.tokens}
          getKey={(t) => t.id}
          empty={<p className="p-6 text-center text-muted">No access token reaches this team.</p>}
          columns={[
            { id: "name", header: "Name", sort: (t) => t.name, cell: (t) => <span className="font-medium">{t.name} <span className="font-mono text-xs text-faint">••••{t.hint}</span></span> },
            { id: "owner", header: "Owner", sort: (t) => t.owner, cell: (t) => <span className="text-muted">{t.owner}</span> },
            { id: "scope", header: "Reaches", cell: (t) => <Pill>{t.scoped ? "This team" : "All their teams"}</Pill> },
            { id: "used", header: "Last used", cell: (t) => <span className="text-muted">{t.last_used_at ? when(t.last_used_at) : "Never"}</span> },
            { id: "menu", header: "", className: "w-12", cell: (t) => t.scoped && <Button variant="ghost" size="icon" aria-label={`Delete token ${t.name}`} onClick={() => setRemoving(t)}><Trash2 strokeWidth={1.5} /></Button> },
          ]}
        />
      </section>
      <FormCard title="Two-Factor Authentication" description="Sign-in is handled by Transform ID, which does not offer a second factor yet, so it cannot be required here." />
      <ConfirmDialog open={revoking} onOpenChange={setRevoking} tone="danger" title="Revoke all access tokens?" description="Every token made before now stops working in this team, including scripts and CI. People make new ones from their account." confirmLabel="Revoke All"
        onConfirm={() => m.revoke.mutateAsync().then(() => void toast.success("Tokens revoked"))} />
      <ConfirmDialog open={!!removing} onOpenChange={(o) => !o && setRemoving(undefined)} tone="danger" title={`Delete ${removing?.name ?? ""}?`} description="Anything using it stops at once." confirmLabel="Delete"
        onConfirm={() => m.remove.mutateAsync(removing!.id).then(() => void toast.success("Token deleted"))} />
    </>
  );
}

export function SecurityPage() {
  return <TeamPage title="Security" description="Rules for what may deploy, and what may reach this team.">{(c) => <Body org={c.org} owner={c.owner} />}</TeamPage>;
}
