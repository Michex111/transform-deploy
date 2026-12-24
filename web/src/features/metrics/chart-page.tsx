import { ContainerOnly } from "@/components/app/container-only";
import { LoadErrorCard } from "@/components/app/load-error";
import { useParams } from "@tanstack/react-router";
import { ChevronLeft, FileQuestion } from "lucide-react";
import { NavLink } from "@/components/app/nav-link";
import { ChartCard } from "@/components/app/chart-card";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { number } from "@/lib/format";
import { paths } from "@/lib/paths";
import { chartById, chartRows, stats } from "@/lib/metrics";
import type { MetricSeries } from "@/api/types";
import { seriesValues } from "./metrics";
import { MetricsControls, useMetricsView } from "./shared";

/** One chart large, with min, average, p95 and max of every line underneath. */
export const MetricsChartPage = () => <ContainerOnly title="Instances"><MetricsChartView /></ContainerOnly>;

function MetricsChartView() {
  const { chart } = useParams({ strict: false }) as { chart?: string };
  const def = chartById(chart);
  const v = useMetricsView(def ? [def] : []);
  if (!def) return <EmptyState icon={<FileQuestion strokeWidth={1.5} />} title="No such chart">{`There is no metric called “${chart}”.`}</EmptyState>;
  const by = new Map<string, MetricSeries>((v.q.data?.series ?? []).map((s) => [s.name, s]));
  const q = new URLSearchParams();
  if (v.range.value !== "1h") q.set("range", v.range.value);
  if (v.instance !== undefined) q.set("instance", String(v.instance));
  return (
    <div className="mx-auto max-w-6xl p-6">
      <NavLink href={`${paths.metrics(v.org, v.projectId, v.se)}${q.size ? `?${q}` : ""}`} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-fg">
        <ChevronLeft className="size-4" strokeWidth={1.5} /> Instances
      </NavLink>
      <PageHeader title={def.title} description={def.description} actions={<MetricsControls org={v.org} serviceEnvId={v.selected?.id} instance={v.instance} />} />
      {v.q.isLoadingError ? (
        <LoadErrorCard query={v.q} what="this chart" />
      ) : v.loading ? (
        <Skeleton className="h-[460px]" />
      ) : (
        <div className="grid gap-4">
          <ChartCard
            title={def.title}
            height={360}
            startLabel={v.range.start}
            withDate={v.range.seconds >= 86400}
            markers={v.markers}
            data={chartRows(v.q.data?.series ?? [], def.lines.map((l) => l.name))}
            yFormat={(x) => number(x, def.unit)}
            series={seriesValues(def, by)}
          />
          <Card role="region" aria-label="Summary">
            <CardHeader>
              <CardTitle>Summary</CardTitle>
            </CardHeader>
            <table className="w-full text-left">
              <thead>
                <tr className="text-muted">
                  {["Series", "Min", "Average", "p95", "Max", "Latest"].map((h, i) => (
                    <th key={h} scope="col" className={`h-9 px-4 font-normal ${i ? "text-right" : ""}`}>{h}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {def.lines.map((l) => {
                  const s = stats(by.get(l.name));
                  const f = (n: number | undefined) => (n === undefined ? "—" : number(n, def.unit));
                  return (
                    <tr key={l.name} className="border-t border-[var(--ds-chart-grid)]">
                      <th scope="row" className="h-10 px-4 font-normal">
                        <span className="flex items-center gap-2"><span aria-hidden className="size-2 rounded-full" style={{ background: l.color }} />{l.label}</span>
                      </th>
                      {[s?.min, s?.avg, s?.p95, s?.max, s?.last].map((n, i) => (
                        <td key={i} className="num h-10 px-4 text-right">{f(n)}</td>
                      ))}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </Card>
        </div>
      )}
    </div>
  );
}
