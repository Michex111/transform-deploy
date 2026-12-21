import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useObsSummary, type ObsSummary } from "@/api/observability";
import { rangeGates, usePlatformLimits, type EdgeBucket, type EdgeGroup } from "@/api/platform";
import type { Series } from "@/components/app/chart-card";
import { EnvSelect } from "@/components/app/env-select";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { useSetSearch } from "@/lib/search";
import { timeWindow } from "@/lib/timerange";
import { paths } from "@/lib/paths";
import type { QuerySpec } from "@/lib/observability";

/** Where an observability page is: the org (every service), or one service in one environment; plus the range and environment the URL asks for. */
export function useObsScope() {
  const { org = "", projectId, se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const range = useUrlRange("12h");
  const limits = usePlatformLimits(org).data?.limits;
  const env = typeof search.env === "string" ? search.env : undefined;
  const w = timeWindow(range.value, range.since, range.until);
  return { org, projectId, se, env, range, gates: rangeGates(limits), limits, set, search, scope: se ? ("service" as const) : ("org" as const), spanMs: w.to - w.from };
}
export type ObsScope = ReturnType<typeof useObsScope>;

/** The requests summary for the page's scope, grouped by one dimension. */
export function useObs(group: EdgeGroup, limit = 50) {
  const s = useObsScope();
  const q = useObsSummary(s.org, { serviceEnvId: s.se, env: s.env, range: s.range, group, limit });
  return { ...s, q };
}

/** Environment select (org pages only: a service already is one environment) on the left, the time range on the right. */
export function ObsToolbar({ s, envs = [], extra }: { s: ObsScope; envs?: string[]; extra?: ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
      <div className="flex items-center gap-2">{s.scope === "org" && <EnvSelect envs={envs} value={s.env} onChange={(v) => s.set({ env: v })} />}</div>
      <div className="flex items-center gap-2">
        {extra}
        <TimeRange {...s.range} gates={s.gates} />
      </div>
    </div>
  );
}

/** The labels under a chart: the start of the range, and whether the tooltip needs the day. */
export const axisOf = (s: ObsScope) => ({ startLabel: s.range.value === "custom" ? "Start" : `${s.range.value} ago`, withDate: s.spanMs > 86_400_000 });

const BLUE = "var(--ds-blue-700)";
const AMBER = "var(--ds-amber-700)";
const RED = "var(--ds-red-700)";
const GRAY = "var(--ds-gray-600)";
const TEAL = "var(--ds-teal-700)";
export const COLOR = { BLUE, AMBER, RED, GRAY, TEAL };

export type BucketKey = keyof Omit<EdgeBucket, "t">;
/** Rows `{t, <key>: n}` for a chart, from the summary's buckets. */
export const bucketRows = (d: ObsSummary | undefined, keys: BucketKey[]): Record<string, number>[] => (d?.series ?? []).map((b) => Object.fromEntries([["t", b.t], ...keys.map((k) => [k, b[k]] as const)])) as Record<string, number>[];
export const total = (d: ObsSummary | undefined, key: BucketKey) => (d?.series ?? []).reduce((a, b) => a + b[key], 0);
export const pct = (n: number, of: number) => (of ? (n / of) * 100 : 0);

export interface ChartSpec {
  title: string;
  unit: "count" | "bytes";
  keys: { key: BucketKey; label: string; color: string }[];
  explore?: Partial<QuerySpec>;
}
export function chartSeries(spec: ChartSpec, d: ObsSummary | undefined, fmt: (n: number) => string): Series[] {
  return spec.keys.map((k) => ({ key: k.key, label: k.label, color: k.color, value: fmt(total(d, k.key)) }));
}

/** Where a service's own observability page is (the org tables drill into it). */
export const serviceObs = (org: string, projectId: string | undefined, se: string | undefined, sub = "") => (projectId && se ? paths.serviceArea(org, projectId, se, "observability", sub) : undefined);

/** A link to the query page with a query filled in (what a chart's "Explore query" button opens). */
export function useExplore() {
  const s = useObsScope();
  const router = useRouter();
  return (q: Partial<QuerySpec>) => {
    const base = s.scope === "service" ? paths.serviceArea(s.org, s.projectId!, s.se!, "observability", "query") : paths.orgArea(s.org, "observability", "query");
    const p = new URLSearchParams();
    if (q.metric) p.set("metric", q.metric);
    if (q.agg) p.set("agg", q.agg);
    if (q.by?.length) p.set("by", q.by.join(","));
    if (s.range.value !== "12h") p.set("range", s.range.value);
    if (s.range.since) p.set("since", s.range.since);
    if (s.range.until) p.set("until", s.range.until);
    if (s.env) p.set("env", s.env);
    void router.history.push(`${base}${p.size ? `?${p}` : ""}`);
  };
}
