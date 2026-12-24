import { useCreateParam } from "@/lib/use-create-param";
import { LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { Boxes, Copy, MoreHorizontal, Plus } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useSandboxMutations, useSandboxes } from "@/api/sandbox";
import { CodeTabs } from "@/components/app/code-tabs";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Steps } from "@/components/app/steps";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { RadioCards } from "@/components/ui/radio-card";
import { Skeleton } from "@/components/ui/skeleton";
import { when } from "@/lib/format";

import { AGENTS, AGENT_CMD, GOALS, createCommand, runtimeLabel, setupPrompt, timeLeft, type Goal, type Sandbox } from "@/lib/sandbox";
import { CreateSandboxSheet, SbStatus, useSb, type Sb } from "./shared";

/** What to do with a sandbox, from a row or from its page. */
export function useSandboxActions(sb: Sb) {
  const m = useSandboxMutations(sb.org);
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : "That did not work");
  return {
    m,
    snapshot: (s: Sandbox) => m.snapshot.mutate({ id: s.id }, { onSuccess: (x) => toast.success(`Snapshot ${x.name} created`), onError: fail }),
    stop: (s: Sandbox) => m.stop.mutateAsync(s.id).then(() => toast.success(`${s.name} stopped`)),
    remove: (s: Sandbox) => m.remove.mutateAsync(s.id).then(() => toast.success(`${s.name} deleted`)),
  };
}

function GetStarted({ onCreate, canEdit }: { onCreate: () => void; canEdit: boolean }) {
  const [goal, setGoal] = useState<Goal>("agent");
  return (
    <Card className="p-6">
      <h2 className="text-xl font-semibold tracking-[var(--tracking-ui)]">Get Started with Sandbox</h2>
      <p className="mt-1 text-muted">Choose what you want to run.</p>
      <div className="mt-4"><RadioCards label="What to run" value={goal} onChange={setGoal} options={GOALS} /></div>
      <h3 className="mb-4 mt-8 font-semibold">Set Up</h3>
      <Steps
        steps={[
          { title: "Create the Sandbox", description: "From the command line, or with the button below.", children: <div className="grid gap-3"><CodeTabs label="Create" tabs={[{ label: "CLI", code: createCommand(goal) }]} /><div className="flex flex-wrap gap-2"><Button variant="primary" disabled={!canEdit} onClick={onCreate}><Plus strokeWidth={1.5} /> Create Sandbox</Button>{goal === "agent" && <Button variant="secondary" onClick={() => copyToast(setupPrompt(goal), "Prompt copied")}><Copy strokeWidth={1.5} /> Copy Prompt for Agent</Button>}</div></div> },
          { title: goal === "agent" ? "Start the Coding Agent" : goal === "code" ? "Run your code" : "Run the generated code", children: <CodeTabs label="Run" tabs={goal === "agent" ? AGENTS.map((a) => ({ label: a, code: `${AGENT_CMD[a]}  # opens in the sandbox's shell` })) : [{ label: "Shell", code: goal === "code" ? "node server.js" : "python generated.py" }]} /> },
          { title: "Exit the Sandbox", description: "Closing the shell leaves the sandbox running until its timeout. Take a snapshot first to keep its files for the next one." },
        ]}
      />
    </Card>
  );
}

export function SandboxesOverview() {
  const sb = useSb();
  const q = useSandboxes(sb.org);
  const a = useSandboxActions(sb);
  const [create, setCreate] = useState(false);
  useCreateParam(() => setCreate(true), sb.canEdit);
  const [stopping, setStopping] = useState<Sandbox>();
  const [deleting, setDeleting] = useState<Sandbox>();
  const items = q.data?.items ?? [];
  const full = !!q.data && q.data.running >= q.data.limit;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Sandboxes" description="Run code in a clean machine that stops by itself." actions={items.length > 0 && <Button variant="primary" disabled={!sb.canEdit || full} title={full ? "Your plan's running sandboxes are in use. Stop one first." : undefined} onClick={() => setCreate(true)}><Plus strokeWidth={1.5} /> Create Sandbox</Button>} />
      {q.isLoadingError ? <LoadErrorCard query={q} what="sandboxes" /> : q.isLoading ? (
        <Skeleton className="h-64" />
      ) : items.length === 0 ? (
        <GetStarted onCreate={() => setCreate(true)} canEdit={sb.canEdit} />
      ) : (
        <>
          <DataTable
            rows={items}
            getKey={(s) => s.id}
            onRowClick={(s) => sb.open(s.id)}
            empty={<EmptyState icon={<Boxes strokeWidth={1.5} />} title="No sandboxes">Create one to get started.</EmptyState>}
            columns={[
              { id: "name", header: "Name", sort: (s) => s.name, cell: (s) => <span className="font-medium">{s.name}</span> },
              { id: "status", header: "Status", sort: (s) => s.status, cell: (s) => <SbStatus sb={s} /> },
              { id: "runtime", header: "Runtime", cell: (s) => <span className="text-muted">{runtimeLabel(s.runtime)}</span> },
              { id: "created", header: "Created", sort: (s) => s.created_at, cell: (s) => <span className="text-muted">{when(s.created_at)}</span> },
              { id: "left", header: "Timeout remaining", cell: (s) => <span className="num">{timeLeft(s)}</span> },
              { id: "cpu", header: "CPU", sort: (s) => s.vcpu, cell: (s) => <span className="num">{s.vcpu} vCPU</span> },
              { id: "mem", header: "Memory", sort: (s) => s.memory_gb, cell: (s) => <span className="num">{s.memory_gb} GB</span> },
              {
                id: "menu", header: "", className: "w-12",
                cell: (s) => (
                  <span onClick={(e) => e.stopPropagation()}>
                    <Menu>
                      <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${s.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                      <MenuContent>
                        <MenuItem disabled={!sb.canEdit || s.status !== "running"} onSelect={() => sb.open(s.id, "shell")}>Open shell</MenuItem>
                        <MenuItem disabled={!sb.canEdit} onSelect={() => a.snapshot(s)}>Snapshot</MenuItem>
                        <MenuItem disabled={!sb.canEdit || s.status !== "running"} onSelect={() => setStopping(s)}>Stop</MenuItem>
                        <MenuItem disabled={!sb.canEdit} className="text-red" onSelect={() => setDeleting(s)}>Delete</MenuItem>
                      </MenuContent>
                    </Menu>
                  </span>
                ),
              },
            ]}
          />
          <p className="mt-2 text-[13px] text-muted">Running sandboxes: {q.data?.running} of {q.data?.limit}</p>
        </>
      )}
      {create && <CreateSandboxSheet sb={sb} open onOpenChange={(o) => !o && setCreate(false)} />}
      <ConfirmDialog open={!!stopping} onOpenChange={(o) => !o && setStopping(undefined)} title="Stop sandbox?" description={stopping ? `${stopping.name} stops now. Its files are gone unless you take a snapshot first.` : undefined} confirmLabel="Stop" tone="danger" onConfirm={() => a.stop(stopping!)} />
      <ConfirmDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(undefined)} title="Delete sandbox?" description={deleting ? `${deleting.name} is removed, running or not. Snapshots of it stay.` : undefined} confirmLabel="Delete" tone="danger" onConfirm={() => a.remove(deleting!)} />
    </div>
  );
}
