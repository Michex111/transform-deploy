import { projectName } from "@/lib/project";
import { Braces, Ellipsis, Plus } from "lucide-react";
import { useState } from "react";
import { useSharedEnv, useSharedEnvMutations } from "@/api/env";
import { useProjects } from "@/api/hooks";
import type { Project, SharedEnvVar } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { errorText } from "@/components/app/load-error";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { isEnvKey } from "@/lib/dotenv";
import { when } from "@/lib/format";
import { TeamPage } from "./page";

function EditSheet({ org, edit, projects, onClose }: { org: string; edit?: SharedEnvVar; projects: Project[]; onClose: () => void }) {
  const { set } = useSharedEnvMutations(org);
  const [key, setKey] = useState(edit?.key ?? "");
  const [value, setValue] = useState(edit?.value ?? "");
  const [secret, setSecret] = useState(edit?.secret ?? true);
  const [linked, setLinked] = useState<string[]>(edit?.projects ?? []);
  const [error, setError] = useState<string>();
  // A secret's value is never sent back: leaving it empty keeps it.
  const keeps = !!edit && value === "" && edit.secret;
  const ready = isEnvKey(key.trim()) && (keeps ? secret : value !== "" || !!edit) && !set.isPending;

  async function submit() {
    setError(undefined);
    try {
      await set.mutateAsync({ key: key.trim(), ...(keeps ? {} : { value }), secret, projects: linked });
      toast.success(`Saved ${key.trim()}`);
      onClose();
    } catch (e) {
      setError(errorText(e));
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={edit ? `Edit ${edit.key}` : "Add Shared Variable"} description="Every service in the linked projects gets it. A service's own variable of the same name wins."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!ready} onClick={() => void submit()}>{set.isPending ? "Saving…" : "Save"}</Button></>}>
      <div className="space-y-5 pb-4">
        <Field label="Name"><Input aria-label="Name" className="font-mono" value={key} readOnly={!!edit} onChange={(e) => setKey(e.target.value)} placeholder="SENTRY_DSN" /></Field>
        <Field label="Value" hint={edit?.secret ? "Leave empty to keep the current value." : undefined}><Input aria-label="Value" className="font-mono" type={secret ? "password" : "text"} autoComplete="off" value={value} onChange={(e) => setValue(e.target.value)} /></Field>
        <label className="flex items-center gap-2"><Switch label="Secret" checked={secret} onChange={setSecret} /> Secret: can't be read back after saving</label>
        <div>
          <div className="mb-2 font-medium">Projects</div>
          {projects.length ? <CheckboxList label="Projects" selected={linked} onToggle={(id) => setLinked(linked.includes(id) ? linked.filter((x) => x !== id) : [...linked, id])} items={projects.map((p) => ({ value: p.id, label: p.full_name }))} /> : <p className="text-muted">No projects yet.</p>}
        </div>
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}

function Body({ org, admin }: { org: string; admin: boolean }) {
  const q = useSharedEnv(org);
  const projects = useProjects(org).data ?? [];
  const { remove } = useSharedEnvMutations(org);
  const [sheet, setSheet] = useState<{ edit?: SharedEnvVar }>();
  const [removing, setRemoving] = useState<SharedEnvVar>();
  const names = (ids: string[]) => projects.filter((p) => ids.includes(p.id)).map((p) => projectName(p)).join(", ");
  return (
    <>
      <div className="flex justify-end">{admin && <Button variant="primary" onClick={() => setSheet({})}><Plus strokeWidth={1.5} /> Add Variable</Button>}</div>
      <DataTable<SharedEnvVar>
        rows={q.data ?? []}
        getKey={(v) => v.key}
        loading={q.isLoading}
        query={q}
        what="shared variables"
        empty={<EmptyState icon={<Braces strokeWidth={1.5} />} title="No shared variables">Add one to use the same setting or key in several projects.</EmptyState>}
        columns={[
          { id: "key", header: "Name", sort: (v) => v.key, cell: (v) => <span className="font-mono text-[13px] font-medium">{v.key}</span> },
          { id: "value", header: "Value", cell: (v) => (v.secret ? <Pill>Secret</Pill> : <span className="block max-w-40 truncate font-mono text-[13px] text-muted">{v.value}</span>) },
          { id: "projects", header: "Projects", cell: (v) => <span className="text-muted">{v.projects.length ? names(v.projects) : "None"}</span> },
          { id: "updated", header: "Updated", sort: (v) => v.updated_at, cell: (v) => <span className="text-muted">{when(v.updated_at)}{v.updated_by ? ` by ${v.updated_by}` : ""}</span> },
          { id: "menu", header: "", className: "w-12", cell: (v) => admin && (
            <Menu>
              <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${v.key}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => setSheet({ edit: v })}>Edit</MenuItem>
                <MenuItem className="text-red" onSelect={() => setRemoving(v)}>Remove</MenuItem>
              </MenuContent>
            </Menu>
          ) },
        ]}
      />
      {sheet && <EditSheet org={org} edit={sheet.edit} projects={projects} onClose={() => setSheet(undefined)} />}
      <ConfirmDialog open={!!removing} onOpenChange={(o) => !o && setRemoving(undefined)} tone="danger" title={`Remove ${removing?.key ?? ""}?`} description="Services in the linked projects restart without it." confirmLabel="Remove"
        onConfirm={() => remove.mutateAsync(removing!.key).then(() => void toast.success(`Removed ${removing!.key}`))} />
    </>
  );
}

export function SharedEnvPage() {
  return <TeamPage title="Shared Variables" description="Variables several projects use. Only admins can change them." min="viewer">{(c) => <Body org={c.org} admin={c.admin} />}</TeamPage>;
}
