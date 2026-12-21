import { useParams, useSearch } from "@tanstack/react-router";
import { Server } from "lucide-react";
import { useMemo } from "react";
import { useDeployments, useMetrics } from "@/api/hooks";
import { useInstances } from "@/api/service";
import type { Marker } from "@/components/app/chart-card";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { TimeRange, useUrlRange, type RangeState } from "@/components/app/time-range";
import { Select } from "@/components/ui/select";
import { shortSha } from "@/lib/format";
import type { ChartDef, MetricsSearch } from "@/lib/metrics";
import { timeWindow } from "@/lib/timerange";
import { useSetSearch } from "@/lib/search";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

/** The service the URL names, the range and instance the search asks for, and what the charts of `defs` show. */
export function useMetricsView(defs: ChartDef[]) {
  const { org = "", projectId = "", se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as MetricsSearch;
  const { selected, isLoading } = useSelectedServiceEnv(org, projectId, se);
  const url = useUrlRange("1h");
  const w = timeWindow(url.value, url.since, url.until);
  const range = { value: url.value, seconds: Math.max(60, Math.round((w.to - w.from) / 1000)), start: url.value === "custom" ? "Start" : `${url.value} ago` };
  const names = useMemo(() => [...new Set(defs.flatMap((d) => d.lines.map((l) => l.name)))], [defs]);
  const q = useMetrics(org, selected?.id, names, range.seconds, search.instance);
  const deployments = useDeployments(org, selected?.id);
  // A release going live is a vertical line on every chart.
  const markers: Marker[] = (deployments.data ?? [])
    .filter((d) => d.status === "succeeded")
    .map((d) => ({ t: Math.floor(Date.parse(d.finished_at ?? d.created_at) / 1000), label: shortSha(d.sha) }));
  return { org, projectId, se: se ?? "", selected, loading: isLoading || !selected || q.isLoading, q, range, instance: search.instance, markers };
}

export function MetricsControls({ org, serviceEnvId, instance }: { org: string; serviceEnvId: string | undefined; instance: number | undefined }) {
  const set = useSetSearch();
  const url = useUrlRange("1h");
  const gates = rangeGates(usePlatformLimits(org).data?.limits);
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
      <TimeRange {...(url as RangeState)} gates={gates} />
    </div>
  );
}
