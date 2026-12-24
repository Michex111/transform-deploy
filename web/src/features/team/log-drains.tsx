import { Plus, ScrollText, Trash2 } from "lucide-react";
import { useState } from "react";
import { useProjects } from "@/api/hooks";
import { useLogDrainMutations, useLogDrains } from "@/api/security";
import type { LogDrain, Project } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { errorText } from "@/components/app/load-error";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { when } from "@/lib/format";
import { projectName } from "@/lib/project";
import { TeamPage } from "./page";

function AddSheet({ org, projects, onClose, onMade }: { org: string; projects: Project[]; onClose: () => void; onMade: (secret: string) => void }) {
  const { create } = useLogDrainMutations(org);
  const [url, setUrl] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  const [error, setError] = useState<string>();
  async function submit() {
    setError(undefined);
    try {
      const r = await create.mutateAsync({ url: url.trim(), projects: chosen });
      onMade(r.secret);
      onClose();
    } catch (e) {
      setError(errorText(e));
    }
  }
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Add Log Drain" description="Runtime log lines written from now on are sent to this address in batches, signed with a secret shown once."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!url.startsWith("https://") || create.isPending} onClick={() => void submit()}>{create.isPending ? "Adding…" : "Add Drain"}</Button></>}>
      <div className="space-y-5 pb-4">
        <Field label="Endpoint URL" hint='Receives POST {"lines":[…]} with an X-Transform-Signature header. Answer 2xx to accept a batch.'><Input aria-label="Endpoint URL" className="font-mono" placeholder="https://logs.example.com/ingest" value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
        <div>
          <div className="mb-2 font-medium">Projects <span className="font-normal text-muted">(none chosen means all)</span></div>
          <CheckboxList label="Projects" selected={chosen} onToggle={(id) => setChosen(chosen.includes(id) ? chosen.filter((x) => x !== id) : [...chosen, id])} items={projects.map((p) => ({ value: p.id, label: projectName(p) }))} />
        </div>
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}

function Body({ org }: { org: string }) {
  const q = useLogDrains(org);
  const projects = useProjects(org).data ?? [];
  const { remove } = useLogDrainMutations(org);
  const [adding, setAdding] = useState(false);
  const [secret, setSecret] = useState<string>();
  const [removing, setRemoving] = useState<LogDrain>();
  const names = (ids: string[]) => (ids.length ? projects.filter((p) => ids.includes(p.id)).map(projectName).join(", ") : "All projects");
  return (
    <>
      <div className="flex justify-end"><Button variant="primary" disabled={(q.data?.length ?? 0) >= 5} onClick={() => setAdding(true)}><Plus strokeWidth={1.5} /> Add Drain</Button></div>
      {secret && (
        <div className="rounded-md bg-amber/10 p-3">
          <p className="text-amber">Copy the signing secret now. It is not shown again.</p>
          <div className="mt-2 flex items-center gap-2"><code aria-label="Signing secret" className="min-w-0 flex-1 break-all font-mono text-[13px]">{secret}</code><CopyButton value={secret} label="Copy signing secret" /></div>
        </div>
      )}
      <DataTable<LogDrain>
        rows={q.data ?? []}
        getKey={(d) => d.id}
        loading={q.isLoading}
        query={q}
        what="log drains"
        empty={<EmptyState icon={<ScrollText strokeWidth={1.5} />} title="No log drains">Send runtime logs to your own service over HTTPS.</EmptyState>}
        columns={[
          { id: "url", header: "Endpoint", cell: (d) => <span className="block max-w-64 truncate font-mono text-[13px]">{d.url}</span> },
          { id: "projects", header: "Projects", cell: (d) => <span className="text-muted">{names(d.projects)}</span> },
          { id: "state", header: "Status", cell: (d) => (d.last_error ? <span className="text-red">Failing: {d.last_error}</span> : <span className="text-muted">{d.last_sent_at ? `Sent ${when(d.last_sent_at)}` : "Nothing sent yet"}</span>) },
          { id: "menu", header: "", className: "w-12", cell: (d) => <Button variant="ghost" size="icon" aria-label={`Remove drain ${d.url}`} onClick={() => setRemoving(d)}><Trash2 strokeWidth={1.5} /></Button> },
        ]}
      />
      {adding && <AddSheet org={org} projects={projects} onClose={() => setAdding(false)} onMade={setSecret} />}
      <ConfirmDialog open={!!removing} onOpenChange={(o) => !o && setRemoving(undefined)} tone="danger" title="Remove this log drain?" description={removing?.url} confirmLabel="Remove"
        onConfirm={() => remove.mutateAsync(removing!.id).then(() => void toast.success("Drain removed"))} />
    </>
  );
}

export function LogDrainsPage() {
  return <TeamPage title="Log Drains" description="Send your services' runtime logs somewhere of your own.">{(c) => <Body org={c.org} />}</TeamPage>;
}
