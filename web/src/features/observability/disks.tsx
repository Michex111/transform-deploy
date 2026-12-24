import { useRouter } from "@tanstack/react-router";
import { HardDrive } from "lucide-react";
import { useDrives } from "@/api/drives";
import { EmptyState } from "@/components/app/empty-state";
import { LoadErrorCard } from "@/components/app/load-error";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { ResourceTable } from "@/components/app/resource-table";
import { StatStrip } from "@/components/app/stat-strip";
import { Meter } from "@/components/ui/meter";
import { DRIVE_STATUS_LABEL, driveStatus, usedPct, type DriveRow } from "@/lib/drives";
import { binarySize, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { useObsScope } from "./shared";

/** How full every disk is, fullest first: the organization's, or the one of the service in the URL. */
export function DisksPage() {
  const s = useObsScope();
  const router = useRouter();
  const q = useDrives(s.org);
  const rows = (q.data?.items ?? []).filter((d) => driveStatus(d) !== "removed" && (s.scope === "org" || d.service_env_id === s.se)).sort((a, b) => usedPct(b) - usedPct(a));
  const sum = (f: (d: DriveRow) => number | null | undefined) => rows.reduce((n, d) => n + (f(d) ?? 0), 0);
  const size = sum((d) => d.size_bytes);
  const used = sum((d) => d.used_bytes);
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Disks" description={s.scope === "org" ? "How full the disk of every service is." : "How full this service's disk is."} />
      {q.isLoadingError ? <div className="rounded-md bg-surface shadow-card"><LoadErrorCard query={q} what="disks" /></div> : (
        <>
          <div className="mb-4">
            <StatStrip stats={[
              { label: "Used", value: binarySize(used) },
              { label: "Provisioned", value: binarySize(size) },
              { label: "In use", tag: "%", value: size ? `${Math.round((used / size) * 100)}%` : "—" },
              { label: "Nearly full", tag: "80%+", value: String(rows.filter((d) => usedPct(d) >= 80).length) },
            ]} />
          </div>
          <ResourceTable
            rows={rows}
            getKey={(d) => d.service_env_id}
            loading={q.isLoading}
            query={q}
            what="disks"
            search={s.scope === "org" ? { placeholder: "Search disks…", text: (d) => `${d.project_name} ${d.service_name} ${d.environment_name} ${d.host ?? ""}` } : undefined}
            onRowClick={(d) => void router.history.push(paths.disk(s.org, d.project_id, d.service_env_id))}
            empty={<EmptyState icon={<HardDrive strokeWidth={1.5} />} title={s.scope === "org" ? "No disks yet" : "No disk"}>A service gets a disk when run.disk is set in its transform.yaml.</EmptyState>}
            columns={[
              { id: "svc", header: "Service", sort: (d) => d.service_name, cell: (d) => <span className="block py-1"><span className="font-medium">{d.service_name}</span> <span className="text-muted">· {d.environment_name}</span><span className="block text-[13px] text-muted">{d.project_name}</span></span> },
              { id: "used", header: "Used", sort: (d) => usedPct(d), className: "w-64", cell: (d) => <Meter label="" name={`Disk of ${d.service_name} · ${d.environment_name}`} used={d.used_bytes ?? 0} cap={d.size_bytes ?? 0} format={binarySize} /> },
              { id: "pct", header: "Full", sort: (d) => usedPct(d), cell: (d) => <span className="num">{usedPct(d)}%</span> },
              { id: "host", header: "Host", sort: (d) => d.host ?? "", cell: (d) => <span className="text-muted">{d.host ?? "—"}</span> },
              { id: "at", header: "Measured", cell: (d) => <span className="text-muted">{d.used_at ? when(d.used_at) : "—"}</span> },
              { id: "status", header: "Status", sort: (d) => driveStatus(d), cell: (d) => <Pill>{DRIVE_STATUS_LABEL[driveStatus(d)]}</Pill> },
            ]}
          />
        </>
      )}
    </div>
  );
}
