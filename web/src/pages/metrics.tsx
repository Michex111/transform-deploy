import { useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Calendar } from "lucide-react";
import { useState } from "react";
import { useMetrics } from "@/api/hooks";
import type { MetricSeries } from "@/api/types";
import { ChartCard } from "@/components/app/chart-card";
import { PageHeader } from "@/components/app/page-header";
import { ServiceEnvSelect } from "@/components/app/service-env-select";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { number } from "@/lib/format";
import { avg, chartRows, last } from "@/lib/metrics";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const ROUTE = "/authed/$org/p/$projectId/metrics" as const;
const RANGES = [
  { value: "3600", label: "Last hour", start: "1h ago" },
  { value: "21600", label: "Last 6 hours", start: "6h ago" },
  { value: "86400", label: "Last 24 hours", start: "24h ago" },
];
const BLUE = "var(--ds-blue-700)";
const AMBER = "var(--ds-amber-700)";
const RED = "var(--ds-red-700)";
const GRAY = "var(--ds-gray-600)";
const TEAL = "var(--ds-teal-700)";

interface Panel { title: string; unit: string; lines: { name: string; label: string; color: string }[]; value?: "last" | "avg" }
const PANELS: Panel[] = [
  { title: "Requests", unit: "per_second", lines: [{ name: "requests", label: "Requests", color: BLUE }] },
  { title: "Responses", unit: "per_second", lines: [{ name: "status_2xx", label: "2XX", color: TEAL }, { name: "status_4xx", label: "4XX", color: AMBER }, { name: "status_5xx", label: "5XX", color: RED }] },
  { title: "Latency", unit: "seconds", lines: [{ name: "latency_p50", label: "p50", color: BLUE }, { name: "latency_p95", label: "p95", color: AMBER }, { name: "latency_p99", label: "p99", color: RED }] },
  { title: "CPU", unit: "percent", lines: [{ name: "cpu", label: "CPU", color: BLUE }] },
  { title: "Memory", unit: "bytes", lines: [{ name: "memory", label: "Used", color: BLUE }, { name: "memory_limit", label: "Limit", color: GRAY }] },
  { title: "Network", unit: "bytes_per_second", lines: [{ name: "network_rx", label: "Incoming", color: AMBER }, { name: "network_tx", label: "Outgoing", color: BLUE }] },
];
const NAMES = [...new Set(PANELS.flatMap((p) => p.lines.map((l) => l.name)))];

export function MetricsPage() {
  const { org, projectId } = useParams({ from: ROUTE });
  const { env } = useSearch({ from: ROUTE });
  const navigate = useNavigate();
  const { all, selected } = useSelectedServiceEnv(org, projectId, env);
  const [range, setRange] = useState("3600");
  const r = RANGES.find((x) => x.value === range)!;
  const q = useMetrics(org, selected?.id, NAMES, Number(range));
  const by = new Map<string, MetricSeries>((q.data?.series ?? []).map((s) => [s.name, s]));

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Metrics" description="Resource use and traffic for the selected service." />
      <div className="mb-4 flex items-center justify-between gap-2">
        <ServiceEnvSelect envs={all} value={selected?.id} onChange={(id) => void navigate({ to: ".", search: { env: id } })} />
        <Select label="Time range" value={range} onChange={setRange} options={RANGES} icon={<Calendar className="size-4 text-muted" strokeWidth={1.5} />} className="min-w-44 justify-between" />
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        {q.isLoading || !selected
          ? PANELS.map((p) => <Skeleton key={p.title} className="h-60" />)
          : PANELS.map((p) => (
              <ChartCard
                key={p.title}
                title={p.title}
                startLabel={r.start}
                data={chartRows(q.data?.series ?? [], p.lines.map((l) => l.name))}
                yFormat={(v) => number(v, p.unit)}
                series={p.lines.map((l) => {
                  const s = by.get(l.name);
                  const v = p.title === "Requests" || p.title === "Responses" || p.title === "Network" ? avg(s) : last(s);
                  return { key: l.name, label: l.label, color: l.color, value: v === undefined ? "—" : number(v, p.unit) };
                })}
              />
            ))}
      </div>
    </div>
  );
}
