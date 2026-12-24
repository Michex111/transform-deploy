import { useParams } from "@tanstack/react-router";
import { Ellipsis, Webhook } from "lucide-react";
import { useState } from "react";
import { useProject } from "@/api/hooks";
import { ApiError } from "@/api/client";
import { useDeployHooks, useHookMutations } from "@/api/project";
import type { DeployHook } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";

/** Make a hook; its address is shown once, here, and can't be read again. */
function CreateHookSheet({ org, projectId, environments, onClose }: { org: string; projectId: string; environments: string[]; onClose: () => void }) {
  const { create } = useHookMutations(org, projectId);
  const [name, setName] = useState("");
  // The default is worked out on each render, so it is right even if the project finished loading after the sheet opened.
  const [chosen, setEnvironment] = useState<string>();
  const environment = chosen ?? (environments.includes("production") ? "production" : environments[0]);
  const [url, setUrl] = useState<string>();
  const [error, setError] = useState<string>();

  async function submit() {
    setError(undefined);
    try {
      setUrl((await create.mutateAsync({ name: name.trim(), environment: environment! })).url);
    } catch (e) {
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't create the hook.");
    }
  }
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={url ? "Deploy hook created" : "Create Deploy Hook"} description={url ? undefined : "Calling its address deploys an environment. Use it from CI or another service."}
      footer={url ? <Button onClick={onClose}>Done</Button> : <><Button variant="secondary" onClick={onClose}>Cancel</Button><Button disabled={!name.trim() || !environment || create.isPending} onClick={() => void submit()}>{create.isPending ? "Creating…" : "Create Hook"}</Button></>}>
      <div className="space-y-5 pb-4">
        {url ? (
          <>
            <div role="status" className="rounded-md bg-amber/10 p-3 text-amber">Copy this address now. For security it won't be shown again.</div>
            <Field label="Hook address"><Input aria-label="Hook address" readOnly value={url} className="font-mono" right={<CopyButton value={url} label="Copy address" />} /></Field>
          </>
        ) : (
          <>
            <Field label="Name" hint="Something that says who calls it, such as ci or release-bot."><Input aria-label="Name" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} autoFocus /></Field>
            <Field label="Environment"><Select label="Environment" value={environment} onChange={setEnvironment} className="w-full justify-between" options={environments.map((n) => ({ value: n, label: n }))} /></Field>
          </>
        )}
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}

export function ProjectHooksPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const role = useRole(org);
  const admin = atLeast(role, "admin");
  const allowed = atLeast(role, "developer");
  const hooks = useDeployHooks(org, projectId, allowed);
  const environments = (useProject(org, projectId).data?.environments ?? []).map((e) => e.name);
  const { revoke } = useHookMutations(org, projectId);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<DeployHook>();

  if (role && !allowed) return <div className="mx-auto max-w-4xl p-6"><EmptyState icon={<Webhook />} title="Developers and up">Deploy hooks are visible to developers, admins and owners.</EmptyState></div>;

  const columns: Column<DeployHook>[] = [
    { id: "name", header: "Name", sort: (h) => h.name.toLowerCase(), cell: (h) => <span className="font-medium">{h.name}</span> },
    { id: "env", header: "Environment", sort: (h) => h.environment, cell: (h) => <Pill className="capitalize">{h.environment}</Pill> },
    { id: "hint", header: "Address", cell: (h) => <span className="font-mono text-[13px] text-muted">{h.hint}</span> },
    { id: "created", header: "Created", sort: (h) => h.created_at, cell: (h) => <span className="text-muted">{when(h.created_at)}</span> },
    { id: "used", header: "Last used", cell: (h) => <span className="text-muted">{h.last_used_at ? when(h.last_used_at) : "Never"}</span> },
    { id: "actions", header: "", className: "w-12 text-right", cell: (h) => !admin ? null : (
      <Menu>
        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${h.name}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent><MenuItem className="text-red" onSelect={() => setRevoking(h)}>Revoke</MenuItem></MenuContent>
      </Menu>
    ) },
  ];

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Deploy hooks" description="Addresses that deploy an environment when called."
        actions={admin ? <Button variant="primary" onClick={() => setCreating(true)}>Create Hook</Button> : <Tooltip content="Only admins can create hooks"><span><Button disabled>Create Hook</Button></span></Tooltip>} />
      <DataTable query={hooks} what="deploy hooks" columns={columns} rows={hooks.data ?? []} getKey={(h) => h.id} loading={hooks.isLoading} empty={<EmptyState icon={<Webhook />} title="No deploy hooks">Create one to deploy from CI or another service with a single request.</EmptyState>} />
      {creating && <CreateHookSheet org={org} projectId={projectId} environments={environments} onClose={() => setCreating(false)} />}
      <ConfirmDialog open={!!revoking} onOpenChange={(o) => !o && setRevoking(undefined)} tone="danger" confirmLabel="Revoke" title={`Revoke ${revoking?.name}?`}
        description="Its address stops working right away and answers 404. Anything that calls it will need a new hook."
        onConfirm={() => revoke.mutateAsync(revoking!.id).then(() => { toast.success(`Revoked ${revoking?.name}`); })} />
    </div>
  );
}
