import type { MetricSeries } from "@/api/types";

/** Merge named series into rows `{t, <name>: value}` the chart can plot. */
export function chartRows(series: MetricSeries[], names: string[]): Record<string, number>[] {
  const rows = new Map<number, Record<string, number>>();
  for (const s of series) {
    if (!names.includes(s.name)) continue;
    for (const p of s.points) {
      const t = p[0];
      const v = p[1];
      if (t == null || v == null) continue;
      const row = rows.get(t) ?? { t };
      row[s.name] = v;
      rows.set(t, row);
    }
  }
  return [...rows.values()].sort((a, b) => a.t! - b.t!);
}

export const last = (s: MetricSeries | undefined): number | undefined => {
  for (let i = (s?.points.length ?? 0) - 1; i >= 0; i--) {
    const v = s!.points[i]?.[1];
    if (v != null) return v;
  }
  return undefined;
};

export const avg = (s: MetricSeries | undefined): number | undefined => {
  const v = (s?.points ?? []).map((p) => p[1]).filter((x): x is number => x != null);
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : undefined;
};

const BLUE = "var(--ds-blue-700)";
const AMBER = "var(--ds-amber-700)";
const RED = "var(--ds-red-700)";
const GRAY = "var(--ds-gray-600)";
const TEAL = "var(--ds-teal-700)";

export interface ChartLine { name: MetricSeries["name"]; label: string; color: string }
export interface ChartDef {
  id: string;
  title: string;
  description: string;
  group: "Compute" | "Traffic" | "Latency" | "Network";
  unit: string;
  lines: ChartLine[];
  /** The headline number: the latest point (a level) or the average over the range (a rate). */
  value: "last" | "avg";
}

/** The charts of the Metrics page and its sidebar panel, in order. */
export const CHARTS: ChartDef[] = [
  { id: "cpu", title: "CPU", description: "Share of the instance's CPU in use, summed over instances.", group: "Compute", unit: "percent", value: "last", lines: [{ name: "cpu", label: "CPU", color: BLUE }] },
  { id: "memory", title: "Memory", description: "Memory in use against the instance type's limit.", group: "Compute", unit: "bytes", value: "last", lines: [{ name: "memory", label: "Used", color: BLUE }, { name: "memory_limit", label: "Limit", color: GRAY }] },
  { id: "restarts", title: "Restarts", description: "How often the container restarted.", group: "Compute", unit: "count", value: "last", lines: [{ name: "restarts", label: "Restarts", color: AMBER }] },
  { id: "requests", title: "Requests", description: "Requests per second reaching the service.", group: "Traffic", unit: "per_second", value: "avg", lines: [{ name: "requests", label: "Requests", color: BLUE }] },
  { id: "responses", title: "Responses", description: "Responses per second by status class.", group: "Traffic", unit: "per_second", value: "avg", lines: [{ name: "status_2xx", label: "2XX", color: TEAL }, { name: "status_3xx", label: "3XX", color: GRAY }, { name: "status_4xx", label: "4XX", color: AMBER }, { name: "status_5xx", label: "5XX", color: RED }] },
  { id: "latency", title: "Latency", description: "How long the service took to answer, by percentile.", group: "Latency", unit: "seconds", value: "last", lines: [{ name: "latency_p50", label: "p50", color: BLUE }, { name: "latency_p95", label: "p95", color: AMBER }, { name: "latency_p99", label: "p99", color: RED }] },
  { id: "network", title: "Network", description: "Bytes per second into and out of the service.", group: "Network", unit: "bytes_per_second", value: "avg", lines: [{ name: "network_rx", label: "Incoming", color: AMBER }, { name: "network_tx", label: "Outgoing", color: BLUE }] },
];
export const chartById = (id: string | undefined) => CHARTS.find((c) => c.id === id);
export const GROUPS = ["Compute", "Traffic", "Latency", "Network"] as const;

export const METRIC_RANGES = [
  { value: "1h", label: "Last hour", seconds: 3600, start: "1h ago" },
  { value: "6h", label: "Last 6 hours", seconds: 21600, start: "6h ago" },
  { value: "24h", label: "Last 24 hours", seconds: 86400, start: "24h ago" },
  { value: "7d", label: "Last 7 days", seconds: 604800, start: "7d ago" },
] as const;
export type MetricRange = (typeof METRIC_RANGES)[number]["value"];
export interface MetricsSearch { range?: MetricRange; instance?: number }
export const rangeOf = (v: string | undefined) => METRIC_RANGES.find((r) => r.value === v) ?? METRIC_RANGES[0];

export interface SeriesStats { min: number; avg: number; p95: number; max: number; last: number }
/** Min, average, 95th percentile, max and latest of what was measured (nulls are gaps, not zeros). */
export function stats(s: MetricSeries | undefined): SeriesStats | undefined {
  const v = (s?.points ?? []).map((p) => p[1]).filter((x): x is number => x != null);
  if (!v.length) return undefined;
  const sorted = [...v].sort((a, b) => a - b);
  return {
    min: sorted[0]!,
    max: sorted[sorted.length - 1]!,
    avg: v.reduce((a, b) => a + b, 0) / v.length,
    p95: sorted[Math.min(sorted.length - 1, Math.ceil(sorted.length * 0.95) - 1)]!,
    last: v[v.length - 1]!,
  };
}
