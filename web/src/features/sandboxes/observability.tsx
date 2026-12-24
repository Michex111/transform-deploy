import { LoadErrorCard } from "@/components/app/load-error";
import { ChartCard } from "@/components/app/chart-card";
import { PageHeader } from "@/components/app/page-header";
import { PillCell, ResourceTable } from "@/components/app/resource-table";
import { SbStatus } from "./shared";
import { Skeleton } from "@/components/ui/skeleton";
import { useRouter } from "@tanstack/react-router";
import { useSandboxUsage } from "@/api/sandbox";
import { COLOR, ObsToolbar, axisOf, useObsScope } from "@/features/observability/shared";
import { bytes, number } from "@/lib/format";
import { paths } from "@/lib/paths";

/** Observability → Sandboxes (org only): how many were made and running over time, and what each used. */
export function SandboxObservabilityPage() {
  const s = useObsScope();
  const router = useRouter();
  const q = useSandboxUsage(s.org, s.range);
  const d = q.data;
  const rows = (keys: ("created" | "running")[]) => (d?.series ?? []).map((b) => Object.fromEntries([["t", b.t], ...keys.map((k) => [k, b[k]])])) as Record<string, number>[];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Sandboxes" description="Sandboxes made and running, and what each one used." />
      <ObsToolbar s={s} />
      {q.isLoadingError ? <LoadErrorCard query={q} what="sandbox usage" /> : q.isLoading || !d ? <Skeleton className="h-64" /> : (
        <div className="grid gap-4 md:grid-cols-2">
          <ChartCard title="Sandbox Creations" expandable height={170} data={rows(["created"])} yFormat={(n) => number(n)} {...axisOf(s)} series={[{ key: "created", label: "Created", color: COLOR.BLUE, value: number(d.series.reduce((a, b) => a + b.created, 0)) }]} />
          <ChartCard title="Running sandboxes" expandable height={170} data={rows(["running"])} yFormat={(n) => number(n)} {...axisOf(s)} series={[{ key: "running", label: "Running", color: COLOR.TEAL, value: number(Math.max(0, ...d.series.map((b) => b.running))) }]} />
        </div>
      )}
      <div className="mt-6">
        <ResourceTable query={q} what="sandbox usage"
          rows={d?.sandboxes ?? []}
          getKey={(r) => r.id}
          loading={q.isLoading}
          search={{ placeholder: "Search sandboxes…", text: (r) => r.name }}
          onRowClick={(r) => void router.history.push(`${paths.orgArea(s.org, "sandboxes")}/${r.id}`)}
          columns={[
            { id: "name", header: "Sandbox", sort: (r) => r.name, cell: (r) => <span className="flex items-center gap-3 font-medium">{r.name}<SbStatus sb={{ status: r.status as "running" }} /></span> },
            { id: "cpu", header: "Active CPU Time", sort: (r) => r.cpu_seconds, cell: (r) => <PillCell value={`${number(r.cpu_seconds)}s`} /> },
            { id: "mem", header: "Provisioned Memory", sort: (r) => r.memory_gb, cell: (r) => <span className="num">{r.memory_gb} GB</span> },
            { id: "in", header: "Data Transfer In", sort: (r) => r.transfer_in, cell: (r) => <span className="num">{bytes(r.transfer_in)}</span> },
            { id: "out", header: "Data Transfer Out", sort: (r) => r.transfer_out, cell: (r) => <span className="num">{bytes(r.transfer_out)}</span> },
          ]}
          empty={<p className="p-6 text-center text-muted">No sandboxes in this time range.</p>}
        />
      </div>
    </div>
  );
}
