import { useParams } from "@tanstack/react-router";
import { Server } from "lucide-react";
import { useDeployment } from "@/api/hooks";
import type { DeploymentTarget } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { Pill } from "@/components/app/pill";
import { DataTable } from "@/components/ui/data-table";
import { when } from "@/lib/format";
import { TargetStatus } from "./targets";

/** Where this deployment ran: one row per instance, with the host and how it went. */
export function DeploymentInstancesPage() {
  const { org = "", deploymentId = "" } = useParams({ strict: false }) as { org?: string; deploymentId?: string };
  const q = useDeployment(org, deploymentId);
  const targets = q.data?.targets ?? [];
  return (
    <div className="mx-auto max-w-5xl p-6">
      <DataTable<DeploymentTarget> query={q} what="instances"
        getKey={(t) => String(t.instance)}
        rows={targets}
        loading={q.isLoading}
        empty={<EmptyState icon={<Server />} title="No instances">A static site, or a deployment that has not started, has no instances.</EmptyState>}
        columns={[
          { id: "i", header: "Instance", sort: (t) => t.instance, cell: (t) => <span className="font-mono">#{t.instance}</span> },
          { id: "h", header: "Host", sort: (t) => t.host_name, cell: (t) => t.host_name },
          { id: "s", header: "Status", sort: (t) => t.status, cell: (t) => <span className="inline-flex items-center gap-2"><TargetStatus status={t.status} />{t.kept && <Pill>Kept</Pill>}</span> },
          { id: "p", header: "Port", cell: (t) => <span className="num">{t.port ?? "—"}</span> },
          { id: "f", header: "Finished", cell: (t) => <span className="text-muted">{t.finished_at ? when(t.finished_at) : "—"}</span> },
        ]}
      />
    </div>
  );
}
