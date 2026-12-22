import { LoadErrorCard } from "@/components/app/load-error";
import { ChevronRight } from "lucide-react";
import { NavLink } from "@/components/app/nav-link";
import { ChartCard } from "@/components/app/chart-card";
import { PageHeader } from "@/components/app/page-header";
import { Skeleton } from "@/components/ui/skeleton";
import { number } from "@/lib/format";
import { paths } from "@/lib/paths";
import { avg, CHARTS, chartRows, last, type ChartDef } from "@/lib/metrics";
import type { MetricSeries } from "@/api/types";
import { MetricsControls, useMetricsView } from "./shared";

/** The headline numbers under a chart's title: one per line, the latest value or the average over the range. */
export function seriesValues(def: ChartDef, by: Map<string, MetricSeries>) {
  return def.lines.map((l) => {
    const s = by.get(l.name);
    const v = def.value === "avg" ? avg(s) : last(s);
    return { key: l.name, label: l.label, color: l.color, value: v === undefined ? "—" : number(v, def.unit) };
  });
}

export function MetricsPage() {
  const v = useMetricsView(CHARTS);
  const q = new URLSearchParams();
  if (v.range.value !== "1h") q.set("range", v.range.value);
  if (v.instance !== undefined) q.set("instance", String(v.instance));
  const tail = q.size ? `?${q}` : "";
  const by = new Map<string, MetricSeries>((v.q.data?.series ?? []).map((s) => [s.name, s]));
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Instances" description="Resource use and traffic for the selected service." actions={<MetricsControls org={v.org} serviceEnvId={v.selected?.id} instance={v.instance} />} />
      {v.q.isLoadingError && <LoadErrorCard query={v.q} what="metrics" />}
      <div className="grid gap-4 md:grid-cols-2">
        {v.q.isLoadingError ? null : v.loading
          ? CHARTS.map((c) => <Skeleton key={c.id} className="h-60" />)
          : CHARTS.map((c) => (
              <ChartCard
                key={c.id}
                title={c.title}
                startLabel={v.range.start}
                withDate={v.range.seconds >= 86400}
                markers={v.markers}
                data={chartRows(v.q.data?.series ?? [], c.lines.map((l) => l.name))}
                yFormat={(x) => number(x, c.unit)}
                series={seriesValues(c, by)}
                action={
                  <NavLink href={`${paths.metricsChart(v.org, v.projectId, v.se, c.id)}${tail}`} aria-label={`Open ${c.title}`} className="flex size-7 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg">
                    <ChevronRight className="size-4" strokeWidth={1.5} />
                  </NavLink>
                }
              />
            ))}
      </div>
    </div>
  );
}
