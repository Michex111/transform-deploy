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
