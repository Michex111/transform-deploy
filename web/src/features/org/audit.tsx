import { auditCsv, downloadCsv, fetchAudit } from "@/lib/audit-export";
import { toastError } from "@/lib/toast-error";
import { useParams } from "@tanstack/react-router";
import { Download, ShieldCheck } from "lucide-react";
import { useState } from "react";
import { useAudit } from "@/api/org";
import type { AuditEntry } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { DataTable, type Column } from "@/components/ui/data-table";
import { when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";

const ACTOR = { user: "A person", api_key: "An API key", system: "Transform" } as const;

export function AuditPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const role = useRole(org);
  const allowed = atLeast(role, "admin");
  const q = useAudit(org, allowed);
  const rows = (q.data?.pages ?? []).flatMap((p) => p.items);
  const [exporting, setExporting] = useState(false);
  async function exportCsv() {
    setExporting(true);
    try {
      downloadCsv(`${org}-audit-log.csv`, auditCsv(await fetchAudit(org)));
    } catch (e) {
      toastError(e);
    } finally {
      setExporting(false);
    }
  }

  if (role && !allowed) return <div className="mx-auto max-w-5xl p-6"><EmptyState icon={<ShieldCheck />} title="Admins only">The audit log is visible to admins and owners.</EmptyState></div>;

  const columns: Column<AuditEntry>[] = [
    { id: "action", header: "Action", sort: (a) => a.action, cell: (a) => <span className="font-mono text-[13px]">{a.action}</span> },
    { id: "actor", header: "Actor", cell: (a) => a.actor_name ?? ACTOR[a.actor_kind] },
    { id: "target", header: "Target", cell: (a) => <span><span className="text-muted">{a.target_kind.replace(/_/g, " ")} </span><span className="font-mono text-[13px]">{a.target_id}</span></span> },
    { id: "details", header: "Details", cell: (a) => Object.keys(a.metadata).length === 0 ? <span className="text-faint">—</span> : (
      <details className="group"><summary className="cursor-pointer text-muted hover:text-fg">{Object.keys(a.metadata).length} field{Object.keys(a.metadata).length === 1 ? "" : "s"}</summary><pre className="mt-1 whitespace-pre-wrap font-mono text-xs text-muted">{JSON.stringify(a.metadata, null, 2)}</pre></details>
    ) },
    { id: "when", header: "When", sort: (a) => a.created_at, className: "text-right", cell: (a) => <time dateTime={a.created_at} title={new Date(a.created_at).toLocaleString()} className="text-muted">{when(a.created_at)}</time> },
  ];

  return (
    <div className="mx-auto max-w-5xl p-6">
      <PageHeader title="Audit log" description="Who changed what in this organization, newest first." actions={<Button variant="secondary" disabled={exporting} onClick={() => void exportCsv()}><Download strokeWidth={1.5} /> {exporting ? "Exporting…" : "Export CSV"}</Button>} />
      <DataTable query={q} what="the audit log" columns={columns} rows={rows} getKey={(a) => String(a.id)} loading={q.isLoading} empty={<EmptyState icon={<ShieldCheck />} title="No entries">Changes made by people and API keys show up here.</EmptyState>} />
      {q.hasNextPage && <div className="mt-4 flex justify-center"><Button variant="secondary" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? "Loading…" : "Load more"}</Button></div>}
    </div>
  );
}
