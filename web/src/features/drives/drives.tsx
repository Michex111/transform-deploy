import { useParams, useRouter } from "@tanstack/react-router";
import { HardDrive, Search } from "lucide-react";
import { useState } from "react";
import { useDrives } from "@/api/drives";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { StatStrip } from "@/components/app/stat-strip";
import { Pill } from "@/components/app/pill";
import { DataTable } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Meter } from "@/components/ui/meter";
import { Select } from "@/components/ui/select";
import { binarySize } from "@/lib/format";
import { DRIVE_STATUS_LABEL, driveStatus, usedPct, type DriveRow, type DriveStatus } from "@/lib/drives";
import { paths } from "@/lib/paths";
import { useSetSearch } from "@/lib/search";
import { useSearch } from "@tanstack/react-router";

const TONE: Record<DriveStatus, string> = { attached: "bg-teal/15 text-teal", detached: "bg-amber/15 text-amber", removing: "bg-red/15 text-red", removed: "" };

/** Org → Drives: every service's disk in one table, with what is used. A row opens that service's Disk page. */
export function DrivesPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const search = useSearch({ strict: false }) as { status?: string };
  const set = useSetSearch();
  const router = useRouter();
  const q = useDrives(org);
  const [text, setText] = useState("");
  const all = q.data?.items ?? [];
  const status = search.status as DriveStatus | undefined;
  const t = text.trim().toLowerCase();
  const rows = all.filter((d) => (!status || driveStatus(d) === status) && (!t || `${d.project_name} ${d.service_name} ${d.environment_name}`.toLowerCase().includes(t)));
  const live = all.filter((d) => driveStatus(d) !== "removed");
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Drives" description="Every service's disk in this team, and how full it is." />
      {!q.isLoadingError && (
      <StatStrip
        stats={[
          { label: "Drives", value: String(live.length) },
          { label: "Provisioned", value: binarySize(q.data?.provisioned_bytes ?? 0) },
          { label: "Used", value: binarySize(q.data?.used_bytes ?? 0) },
          { label: "Nearly full", value: String(live.filter((d) => d.warning === "nearly_full" || usedPct(d) >= 80).length) },
        ]}
      />
      )}
      <div className="my-4 flex flex-wrap items-center gap-2">
        <Input aria-label="Search drives" placeholder="Search…" left={<Search strokeWidth={1.5} />} value={text} onChange={(e) => setText(e.target.value)} wrapperClassName="min-w-60 flex-1" />
        <Select
          label="Status"
          value={status ?? "all"}
          onChange={(v) => set({ status: v === "all" ? undefined : v })}
          options={[{ value: "all", label: "All Statuses" }, ...(["attached", "detached", "removing"] as const).map((s) => ({ value: s, label: DRIVE_STATUS_LABEL[s] }))]}
          className="min-w-44 justify-between"
        />
      </div>
      <DataTable<DriveRow> query={q} what="drives"
        rows={rows}
        getKey={(d) => d.service_env_id}
        loading={q.isLoading}
        onRowClick={(d) => void router.history.push(paths.disk(org, d.project_id, d.service_env_id))}
        rowHref={(d) => paths.disk(org, d.project_id, d.service_env_id)}
        empty={<EmptyState icon={<HardDrive strokeWidth={1.5} />} title={all.length ? "No drives match" : "No Drives Yet"}>{all.length ? "Change the search or the status." : "A service gets a drive when run.disk is set in its transform.yaml."}</EmptyState>}
        columns={[
          { id: "svc", header: "Service", sort: (d) => d.service_name, cell: (d) => <span><span className="font-medium">{d.service_name}</span> <span className="text-muted">· {d.environment_name}</span><span className="block text-[13px] text-muted">{d.project_name}</span></span> },
          { id: "use", header: "Used", sort: (d) => usedPct(d), className: "w-64", cell: (d) => <Meter label="" name={`Disk of ${d.service_name} · ${d.environment_name}`} used={d.used_bytes ?? 0} cap={d.size_bytes ?? 0} format={binarySize} /> },
          { id: "mount", header: "Mount", cell: (d) => <span className="font-mono text-[13px]">{d.mount_path}</span> },
          { id: "host", header: "Host", cell: (d) => <span className="text-muted">{d.host ?? "—"}</span> },
          { id: "status", header: "Status", sort: (d) => driveStatus(d), cell: (d) => <span className="flex flex-col items-start gap-1"><Pill className={TONE[driveStatus(d)]}>{DRIVE_STATUS_LABEL[driveStatus(d)]}</Pill>{d.delete_after && <span className="text-[13px] text-muted">{driveStatus(d) === "removed" ? "Deleted" : "Deletes"} on {new Date(d.delete_after).toLocaleDateString("en", { month: "short", day: "numeric" })}</span>}</span> },
        ]}
      />
    </div>
  );
}
