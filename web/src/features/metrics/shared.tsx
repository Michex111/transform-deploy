import { useParams, useSearch } from "@tanstack/react-router";
import { Calendar, Server } from "lucide-react";
import { useMemo } from "react";
import { useDeployments, useMetrics } from "@/api/hooks";
import { useInstances } from "@/api/service";
import type { Marker } from "@/components/app/chart-card";
import { Select } from "@/components/ui/select";
import { shortSha } from "@/lib/format";
import { METRIC_RANGES, rangeOf, type ChartDef, type MetricRange, type MetricsSearch } from "@/lib/metrics";
import { useSetSearch } from "@/lib/search";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

/** The service the URL names, the range and instance the search asks for, and what the charts of `defs` show. */
export function useMetricsView(defs: ChartDef[]) {
  const { org = "", projectId = "", se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as MetricsSearch;
  const { selected, isLoading } = useSelectedServiceEnv(org, projectId, se);
  const range = rangeOf(search.range);
  const names = useMemo(() => [...new Set(defs.flatMap((d) => d.lines.map((l) => l.name)))], [defs]);
  const q = useMetrics(org, selected?.id, names, range.seconds, search.instance);
  const deployments = useDeployments(org, selected?.id);
  // A release going live is a vertical line on every chart.
  const markers: Marker[] = (deployments.data ?? [])
    .filter((d) => d.status === "succeeded")
    .map((d) => ({ t: Math.floor(Date.parse(d.finished_at ?? d.created_at) / 1000), label: shortSha(d.sha) }));
  return { org, projectId, se: se ?? "", selected, loading: isLoading || !selected || q.isLoading, q, range, instance: search.instance, markers };
}

export function MetricsControls({ org, serviceEnvId, range, instance }: { org: string; serviceEnvId: string | undefined; range: MetricRange; instance: number | undefined }) {
  const set = useSetSearch();
  const instances = useInstances(org, serviceEnvId).data?.instances ?? [];
  return (
    <div className="flex items-center gap-2">
      {instances.length > 0 && (
        <Select
          label="Instance"
          value={instance === undefined ? "all" : String(instance)}
          onChange={(v) => set({ instance: v === "all" ? undefined : v })}
          options={[{ value: "all", label: "All instances" }, ...instances.map((i) => ({ value: String(i.instance), label: `#${i.instance} · ${i.host}` }))]}
          icon={<Server className="size-4 text-muted" strokeWidth={1.5} />}
          className="min-w-44 justify-between"
        />
      )}
      <Select label="Time range" value={range} onChange={(v) => set({ range: v === "1h" ? undefined : v })} options={METRIC_RANGES.map((r) => ({ value: r.value, label: r.label }))} icon={<Calendar className="size-4 text-muted" strokeWidth={1.5} />} className="min-w-44 justify-between" />
    </div>
  );
}
