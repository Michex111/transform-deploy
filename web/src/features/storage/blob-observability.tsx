import { LoadErrorCard } from "@/components/app/load-error";
import { useRouter } from "@tanstack/react-router";
import { ChartCard } from "@/components/app/chart-card";
import { PageHeader } from "@/components/app/page-header";
import { PillCell, ResourceTable } from "@/components/app/resource-table";
import { Skeleton } from "@/components/ui/skeleton";
import { useBlobUsage } from "@/api/blob";
import { COLOR, ObsToolbar, axisOf, useObsScope } from "@/features/observability/shared";
import { bytes, number } from "@/lib/format";
import { paths } from "@/lib/paths";

/** Observability → Blob: how much the stores are used. A service's page shows the stores connected to its project. */
export function BlobObservabilityPage() {
  const s = useObsScope();
  const router = useRouter();
  const q = useBlobUsage(s.org, s.range, s.scope === "service" ? s.projectId : undefined);
  const d = q.data;
  const sum = (k: "simple" | "advanced" | "transfer_in" | "transfer_out") => (d?.series ?? []).reduce((a, b) => a + b[k], 0);
  const rows = (keys: string[]) => (d?.series ?? []).map((b) => Object.fromEntries([["t", b.t], ...keys.map((k) => [k, b[k as "simple"]])])) as Record<string, number>[];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Blob" description={s.scope === "service" ? "Stores connected to this project." : "Calls to, and data moved in and out of, your blob stores."} />
      <ObsToolbar s={s} />
      {q.isLoadingError ? <LoadErrorCard query={q} what="blob usage" /> : q.isLoading || !d ? (
        <Skeleton className="h-64" />
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          <ChartCard title="Operations" legend expandable height={170} data={rows(["simple", "advanced"])} yFormat={(n) => number(n)} {...axisOf(s)} series={[{ key: "simple", label: "Simple", color: COLOR.BLUE, value: number(sum("simple")) }, { key: "advanced", label: "Advanced", color: COLOR.AMBER, value: number(sum("advanced")) }]} />
          <ChartCard title="Data Transfer" legend expandable height={170} data={rows(["transfer_out", "transfer_in"])} yFormat={(n) => bytes(n)} {...axisOf(s)} series={[{ key: "transfer_out", label: "Out", color: COLOR.TEAL, value: bytes(sum("transfer_out")) }, { key: "transfer_in", label: "In", color: COLOR.GRAY, value: bytes(sum("transfer_in")) }]} />
        </div>
      )}
      <div className="mt-6">
        <ResourceTable query={q} what="blob usage"
          rows={d?.stores ?? []}
          getKey={(r) => r.id}
          loading={q.isLoading}
          search={{ placeholder: "Search stores…", text: (r) => r.name }}
          onRowClick={(r) => void router.history.push(paths.orgArea(s.org, `stores/blob/${r.id}`))}
          columns={[
            { id: "name", header: "Store", sort: (r) => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
            { id: "size", header: "Size", sort: (r) => r.size, cell: (r) => <span className="num">{bytes(r.size)}</span> },
            { id: "simple", header: "Simple Operations", sort: (r) => r.simple, cell: (r) => <PillCell value={number(r.simple)} series={r.series} /> },
            { id: "advanced", header: "Advanced Operations", sort: (r) => r.advanced, cell: (r) => <span className="num">{number(r.advanced)}</span> },
            { id: "out", header: "Data Transfer Out", sort: (r) => r.transfer_out, cell: (r) => <span className="num">{bytes(r.transfer_out)}</span> },
            { id: "in", header: "Data Transfer In", sort: (r) => r.transfer_in, cell: (r) => <span className="num">{bytes(r.transfer_in)}</span> },
          ]}
          empty={<p className="p-6 text-center text-muted">No blob stores{s.scope === "service" ? " are connected to this project" : " yet"}.</p>}
        />
      </div>
    </div>
  );
}
