import { Camera, MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useSandboxMutations, useSnapshots } from "@/api/sandbox";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { bytes, when } from "@/lib/format";
import type { Snapshot } from "@/lib/sandbox";
import { useSb } from "./shared";

export function SandboxSnapshots() {
  const sb = useSb();
  const q = useSnapshots(sb.org);
  const m = useSandboxMutations(sb.org);
  const [del, setDel] = useState<Snapshot>();
  const start = (s: Snapshot) => m.create.mutateAsync({ snapshot_id: s.id }).then((made) => { toast.success("Sandbox started from the snapshot"); sb.open(made.id); }, (e: Error) => toast.error(e.message));
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Snapshots" description="Reuse a sandbox's filesystem on later runs." />
      <DataTable query={q} what="snapshots"
        rows={q.data ?? []}
        getKey={(s) => s.id}
        loading={q.isLoading}
        empty={<EmptyState icon={<Camera strokeWidth={1.5} />} title="No Snapshots Yet">Take a snapshot of a sandbox, from its page or its row menu, to keep its files.</EmptyState>}
        columns={[
          { id: "name", header: "Name", sort: (s) => s.name, cell: (s) => <span className="font-medium">{s.name}</span> },
          { id: "source", header: "Source sandbox", cell: (s) => <NavLink href={`${sb.base}/${s.sandbox_id}`} className="hover:underline">{s.sandbox_name}</NavLink> },
          { id: "size", header: "Size", sort: (s) => s.size_bytes, cell: (s) => <span className="num">{bytes(s.size_bytes)}</span> },
          { id: "at", header: "Created", sort: (s) => s.created_at, cell: (s) => <span className="text-muted">{when(s.created_at)}</span> },
          {
            id: "menu", header: "", className: "w-12",
            cell: (s) => (
              <Menu>
                <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${s.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  <MenuItem disabled={!sb.canEdit} onSelect={() => void start(s)}>Start sandbox from snapshot</MenuItem>
                  <MenuItem disabled={!sb.canEdit} className="text-red" onSelect={() => setDel(s)}>Delete</MenuItem>
                </MenuContent>
              </Menu>
            ),
          },
        ]}
      />
      <ConfirmDialog open={!!del} onOpenChange={(o) => !o && setDel(undefined)} tone="danger" title="Delete snapshot?" description={del ? `${del.name} is deleted. Sandboxes already started from it are not affected.` : undefined} confirmLabel="Delete" onConfirm={() => m.removeSnapshot.mutateAsync(del!.id).then(() => toast.success("Snapshot deleted"))} />
    </div>
  );
}
