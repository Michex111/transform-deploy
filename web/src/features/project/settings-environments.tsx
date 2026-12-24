import { useParams } from "@tanstack/react-router";
import { Ellipsis, GitBranch, Layers } from "lucide-react";
import { useState } from "react";
import { useProject, useServiceEnvs } from "@/api/hooks";
import { ApiError } from "@/api/client";
import { useEnvironmentMutations } from "@/api/project";
import type { Environment } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { atLeast, useRole } from "@/lib/roles";

const NAME = /^[a-z][a-z0-9-]{0,30}$/;
const msg = (e: unknown) => (e instanceof ApiError ? (e.detail ?? e.title) : "Something went wrong.");

/** Create (no `env`) or edit an environment. Only what changed is sent when editing. */
function EnvironmentSheet({ org, projectId, env, defaultBranch, onClose }: { org: string; projectId: string; env?: Environment; defaultBranch: string; onClose: () => void }) {
  const { create, update } = useEnvironmentMutations(org, projectId);
  const [name, setName] = useState(env?.name ?? "");
  const [branch, setBranch] = useState(env?.branch ?? defaultBranch);
  const [auto, setAuto] = useState(env?.auto_deploy ?? true);
  const [error, setError] = useState<string>();
  const nameBad = !!name && !NAME.test(name);
  const changed = !env || name !== env.name || branch !== env.branch || auto !== (env.auto_deploy ?? true);
  const pending = create.isPending || update.isPending;

  async function submit() {
    setError(undefined);
    try {
      if (env) await update.mutateAsync({ id: env.id, name: name !== env.name ? name : undefined, branch: branch !== env.branch ? branch.trim() : undefined, auto_deploy: auto !== (env.auto_deploy ?? true) ? auto : undefined });
      else await create.mutateAsync({ name, branch: branch.trim() });
      toast.success(env ? `Saved ${name}` : `Created ${name}`);
      onClose();
    } catch (e) {
      setError(msg(e));
    }
  }
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={env ? `Edit ${env.name}` : "Add Environment"} description={env ? undefined : "An environment deploys one branch of the repository."}
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!name || nameBad || !branch.trim() || !changed || pending} onClick={() => void submit()}>{pending ? "Saving…" : "Save"}</Button></>}>
      <form className="space-y-5 pb-4" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
        <Field label="Name" hint={nameBad ? "Use lowercase letters, digits and dashes, starting with a letter." : env ? "Renaming changes the environment's name everywhere it is shown." : "For example staging or preview."}>
          <Input aria-label="Name" className="font-mono" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </Field>
        <Field label="Branch" hint="Pushes to this branch deploy to the environment.">
          <Input aria-label="Branch" className="font-mono" value={branch} onChange={(e) => setBranch(e.target.value)} left={<GitBranch strokeWidth={1.5} />} />
        </Field>
        {env && (
          <label className="flex items-start gap-2.5">
            <input type="checkbox" className="mt-1 size-4 accent-[var(--ds-blue-700)]" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
            <span><span className="font-medium">Deploy on push</span><span className="block text-muted">Turn off to hold pushes back; deploy by hand instead.</span></span>
          </label>
        )}
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </form>
    </Sheet>
  );
}

export function ProjectEnvironmentsPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const admin = atLeast(useRole(org), "admin");
  const detail = useProject(org, projectId);
  const services = useServiceEnvs(org, projectId).data ?? [];
  const { remove } = useEnvironmentMutations(org, projectId);
  const [editing, setEditing] = useState<Environment | "new">();
  const [deleting, setDeleting] = useState<Environment>();
  const envs = detail.data?.environments ?? [];

  const columns: Column<Environment>[] = [
    { id: "name", header: "Environment", sort: (e) => e.name, cell: (e) => <Pill solid={e.name === "production"} className="capitalize">{e.name}</Pill> },
    { id: "branch", header: "Branch", sort: (e) => e.branch, cell: (e) => <span className="inline-flex items-center gap-1.5 font-mono text-[13px]"><GitBranch className="size-3.5 text-muted" strokeWidth={1.5} />{e.branch}</span> },
    { id: "auto", header: "Deploy on push", cell: (e) => <span className={e.auto_deploy === false ? "text-amber" : "text-muted"}>{e.auto_deploy === false ? "Held back" : "On"}</span> },
    { id: "services", header: "Services", sort: (e) => services.filter((s) => s.environment_name === e.name).length, cell: (e) => <span className="num text-muted">{services.filter((s) => s.environment_name === e.name).length}</span> },
    { id: "actions", header: "", className: "w-12 text-right", cell: (e) => !admin ? null : (
      <Menu>
        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${e.name}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent>
          <MenuItem onSelect={() => setEditing(e)}>Edit</MenuItem>
          <MenuItem className="text-red" onSelect={() => setDeleting(e)}>Delete</MenuItem>
        </MenuContent>
      </Menu>
    ) },
  ];

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Environments" description="Each environment deploys a branch. Services run once per environment."
        actions={admin ? <Button variant="primary" onClick={() => setEditing("new")}>Add Environment</Button> : <Tooltip content="Only admins can change environments"><span><Button disabled>Add Environment</Button></span></Tooltip>} />
      <DataTable query={detail} what="environments" columns={columns} rows={envs} getKey={(e) => e.id} loading={detail.isLoading} empty={<EmptyState icon={<Layers />} title="No environments">Add one to start deploying a branch.</EmptyState>} />
      {editing && detail.data && <EnvironmentSheet org={org} projectId={projectId} env={editing === "new" ? undefined : editing} defaultBranch={detail.data.project.default_branch} onClose={() => setEditing(undefined)} />}
      <ConfirmDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(undefined)} tone="danger" requireText={deleting?.name} confirmLabel="Delete" title={`Delete ${deleting?.name}?`}
        description="An environment with services running in it can't be deleted; delete or suspend them first."
        onConfirm={() => remove.mutateAsync(deleting!.id).then(() => { toast.success(`Deleted ${deleting?.name}`); })} />
    </div>
  );
}
