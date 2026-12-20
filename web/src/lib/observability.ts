import { OPERATORS, newCondition, type Attr, type Condition, type Groups } from "./conditions";

/** What the query page can chart, and how each metric may be combined over a bucket. */
export interface QueryMetric {
  id: string;
  label: string;
  unit: "count" | "bytes" | "ms";
  aggs: string[];
}
export const QUERY_METRICS: QueryMetric[] = [
  { id: "requests", label: "Requests Count", unit: "count", aggs: ["sum"] },
  { id: "errors", label: "Error Count (5xx)", unit: "count", aggs: ["sum"] },
  { id: "latency", label: "Response Time", unit: "ms", aggs: ["avg", "p75", "p95", "p99", "max", "min"] },
  { id: "bytes_out", label: "Data Transfer Out", unit: "bytes", aggs: ["sum"] },
  { id: "bytes_in", label: "Data Transfer In", unit: "bytes", aggs: ["sum"] },
  { id: "cache_hits", label: "Cache Hits", unit: "count", aggs: ["sum"] },
];
export const metricOf = (id: string) => QUERY_METRICS.find((m) => m.id === id) ?? QUERY_METRICS[0]!;
export const AGG_LABELS: Record<string, string> = { sum: "Sum", avg: "Avg", min: "Min", max: "Max", p75: "P75", p95: "P95", p99: "P99" };

/** The things a result can be broken down by, and filtered on. */
export const DIMENSIONS: Attr[] = [
  { id: "service", label: "Service", hint: "The service and environment that answered" },
  { id: "route", label: "Route", hint: "The route pattern that matched" },
  { id: "path", label: "Request Path", hint: "The path requested" },
  { id: "host", label: "Hostname", hint: "The host the request was sent to" },
  { id: "method", label: "Method", hint: "HTTP method", options: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"] },
  { id: "status", label: "Status", hint: "HTTP status code" },
  { id: "cache", label: "Cache", hint: "HIT, MISS or BYPASS", options: ["HIT", "MISS", "BYPASS"] },
  { id: "country", label: "Country", hint: "Client country" },
  { id: "as_name", label: "AS Name", hint: "The network the client is on" },
  { id: "ua", label: "User Agent", hint: "HTTP User-Agent header" },
  { id: "bot", label: "Bot Name", hint: "A known bot, if it is one" },
  { id: "referrer", label: "Referrer", hint: "Where the client came from" },
  { id: "router", label: "Edge Router", hint: "Which router answered" },
  { id: "ip", label: "IP Address", hint: "Client IP address" },
];
export const dimensionOf = (id: string) => DIMENSIONS.find((d) => d.id === id);

export interface QuerySpec {
  metric: string;
  agg: string;
  by: string[];
  /** ORed groups of ANDed conditions. */
  filter: Groups;
  /** Narrow to one service environment (an org-wide query leaves it out). */
  service_env?: string;
  /** Narrow to the environments with this name. */
  env?: string;
}
export interface QueryResult {
  metric: string;
  agg: string;
  by: string[];
  from: number;
  to: number;
  step: number;
  /** Bucket start times, epoch seconds. */
  ts: number[];
  rows: { key: Record<string, string>; total: number; values: number[] }[];
}
export const DEFAULT_QUERY: QuerySpec = { metric: "requests", agg: "sum", by: ["service"], filter: [] };

// -- the filter as text ---------------------------------------------------------------------------------------------
// `status:500 route:/v1/orders OR status:429`. A word is `dimension<op>value`; words are ANDed, ` OR ` separates groups.
// Operators: `:` equals (a comma list means any of), `!:` does not equal, `~` contains, `!~` does not contain,
// `^` starts with, `$` ends with, `=~` matches regex, `?` exists. A value with spaces is wrapped in double quotes.
const SYMBOLS: [string, string][] = [["!:", "neq"], ["!~", "ncontains"], ["=~", "regex"], [":", "eq"], ["~", "contains"], ["^", "starts"], ["$", "ends"]];

const quote = (v: string) => (/[\s"]/.test(v) ? `"${v.replace(/"/g, '\\"')}"` : v);
export function filterToText(groups: Groups): string {
  return groups
    .filter((g) => g.length)
    .map((g) =>
      g
        .map((c) => {
          if (c.op === "exists") return `${c.attr}?`;
          let op = SYMBOLS.find(([, o]) => o === c.op)?.[0];
          if (c.op === "in") op = ":";
          if (c.op === "nin") op = "!:";
          return `${c.attr}${op ?? ":"}${quote(c.value)}`;
        })
        .join(" "),
    )
    .join(" OR ");
}

/** Text → conditions, or the first thing wrong with it. */
export function parseFilter(text: string): { groups: Groups } | { error: string } {
  const groups: Groups = [];
  let cur: Condition[] = [];
  const words = text.match(/(?:[^\s"]+|"(?:[^"\\]|\\.)*")+/g) ?? [];
  for (const w of words) {
    if (w === "OR") {
      if (cur.length) groups.push(cur);
      cur = [];
      continue;
    }
    // Ids come from the position, so the same text always parses to the same conditions (a query key is made of them).
    const id = `f${groups.length}-${cur.length}`;
    if (w.endsWith("?") && dimensionOf(w.slice(0, -1))) {
      cur.push({ ...newCondition(w.slice(0, -1)), id, op: "exists" });
      continue;
    }
    const at = [...w].findIndex((_, i) => SYMBOLS.some(([s]) => w.startsWith(s, i)));
    const sym = at < 0 ? undefined : SYMBOLS.find(([s]) => w.startsWith(s, at))!;
    if (!sym) return { error: `“${w}” needs an operator, like ${w}:value.` };
    const attr = w.slice(0, at);
    if (!dimensionOf(attr)) return { error: `“${attr}” is not something results can be filtered by.` };
    let value = w.slice(at + sym[0].length);
    if (value.startsWith('"') && value.endsWith('"') && value.length > 1) value = value.slice(1, -1).replace(/\\"/g, '"');
    if (!value) return { error: `${attr} needs a value.` };
    let op = sym[1];
    if (value.includes(",") && op === "eq") op = "in";
    if (value.includes(",") && op === "neq") op = "nin";
    cur.push({ ...newCondition(attr), id, op, value });
  }
  if (cur.length) groups.push(cur);
  return { groups };
}
export const operatorLabel = (op: string) => OPERATORS.find((o) => o.value === op)?.label ?? op;

// -- rows → numbers for the chart and CSV ----------------------------------------------------------------------------
const COLORS = ["var(--ds-blue-700)", "var(--ds-amber-700)", "var(--ds-teal-700)", "var(--ds-red-700)", "var(--ds-purple-700)", "var(--ds-gray-600)"];
/** The chart's series (the first few rows) and the merged `{t, s0, s1…}` rows. */
export function resultChart(r: QueryResult, show = 5) {
  const top = r.rows.slice(0, show);
  const series = top.map((row, i) => ({ key: `s${i}`, label: r.by.length ? r.by.map((d) => row.key[d] || "—").join(" · ") : "All", color: COLORS[i % COLORS.length]!, total: row.total }));
  const data = r.ts.map((t, i) => Object.fromEntries([["t", t], ...top.map((row, j) => [`s${j}`, row.values[i] ?? 0] as const)])) as Record<string, number>[];
  return { series, data };
}

const csvCell = (v: string | number) => (/[",\n]/.test(String(v)) ? `"${String(v).replace(/"/g, '""')}"` : String(v));
/** The result table as CSV text. */
export function resultCsv(r: QueryResult): string {
  const head = [...r.by.map((d) => dimensionOf(d)?.label ?? d), `${metricOf(r.metric).label} (${AGG_LABELS[r.agg] ?? r.agg})`];
  return [head, ...r.rows.map((row) => [...r.by.map((d) => row.key[d] ?? ""), row.total])].map((cells) => cells.map(csvCell).join(",")).join("\n") + "\n";
}

export interface Notebook {
  id: string;
  name: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  cells: { id: string; title: string; query: QuerySpec }[];
}
export interface AlertRule {
  id: string;
  name: string;
  query: QuerySpec;
  /** The window the value is computed over, minutes. */
  window_min: number;
  op: "gt" | "lt";
  threshold: number;
  enabled: boolean;
  state: "ok" | "firing" | "disabled";
  /** The value over the window when last checked. */
  value?: number;
  last_fired_at?: string;
  created_at: string;
}
export const describeQuery = (q: QuerySpec) => `${AGG_LABELS[q.agg] ?? q.agg} of ${metricOf(q.metric).label}${q.by.length ? ` by ${q.by.map((d) => dimensionOf(d)?.label ?? d).join(", ")}` : ""}${filterToText(q.filter) ? ` where ${filterToText(q.filter)}` : ""}`;
