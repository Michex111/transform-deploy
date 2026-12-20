/** Distributed traces: a trace is a tree of spans; the list shows spans, or one row per trace (its root). */
export type SpanKind = "server" | "client" | "internal" | "producer" | "consumer";
export const SPAN_KINDS: SpanKind[] = ["server", "client", "internal", "producer", "consumer"];

export interface Span {
  trace_id: string;
  span_id: string;
  parent_id: string | null;
  name: string;
  service: string;
  kind: SpanKind;
  status: "ok" | "error";
  /** Epoch milliseconds. */
  start: number;
  duration_ms: number;
  attributes: Record<string, string>;
}
export interface Trace {
  trace_id: string;
  spans: Span[];
}
/** One row of the Traces list: the root span and what is under it. */
export interface TraceRow {
  trace_id: string;
  start: number;
  method: string;
  route: string;
  path: string;
  status_code: number;
  duration_ms: number;
  span_count: number;
  error: boolean;
}
export type Facet = Record<string, number>;
export interface TraceFacets {
  status: Facet;
  kind: Facet;
  service: Facet;
  span: Facet;
  method: Facet;
  route: Facet;
  path: Facet;
}
export type ListMode = "spans" | "traces";
export interface TraceList {
  list: ListMode;
  total: number;
  items: (Span | TraceRow)[];
  facets: TraceFacets;
}
export interface TracingConfig {
  endpoint: string;
  protocol: string;
  token: string;
}

/** What narrows the list. Each is a list of accepted values (empty = any). */
export interface TraceFilters {
  status: string[];
  kind: string[];
  service: string[];
  span: string[];
  method: string[];
  route: string[];
  path: string[];
  q: string;
}
export const FILTER_KEYS = ["status", "kind", "service", "span", "method", "route", "path"] as const;
export type FilterKey = (typeof FILTER_KEYS)[number];
export const emptyFilters = (): TraceFilters => ({ status: [], kind: [], service: [], span: [], method: [], route: [], path: [], q: "" });
export const filtersActive = (f: TraceFilters) => !!f.q || FILTER_KEYS.some((k) => f[k].length > 0);

// -- the search box ------------------------------------------------------------------------------------------------------
// `service:postgres status:error duration>100 checkout`: words are ANDed. `key:value` matches the field (names and paths
// by "contains", the rest exactly); `duration>N` / `duration<N` compare milliseconds; a bare word is a substring of the span
// name, route or path. A key that is not known is an error the box can show.
const TEXT_KEYS = ["span", "route", "path", "service", "method", "kind", "status", "trace"];
export interface Term {
  key?: string;
  op: ":" | ">" | "<";
  value: string;
}
export function parseTraceQuery(q: string): { terms: Term[] } | { error: string } {
  const terms: Term[] = [];
  for (const w of q.match(/(?:[^\s"]+|"[^"]*")+/g) ?? []) {
    const m = /^(\w+)([:<>])(.*)$/.exec(w);
    if (!m) {
      terms.push({ op: ":", value: w.replace(/^"|"$/g, "") });
      continue;
    }
    const [, key, op, raw] = m as unknown as [string, string, ":" | ">" | "<", string];
    const value = raw.replace(/^"|"$/g, "");
    if (key === "duration") {
      if (op === ":" || !/^\d+(\.\d+)?$/.test(value)) return { error: "duration needs > or < and a number of milliseconds, like duration>100." };
    } else if (!TEXT_KEYS.includes(key)) return { error: `“${key}” is not something spans can be searched by.` };
    else if (op !== ":") return { error: `${key} takes a value after a colon, like ${key}:value.` };
    if (!value) return { error: `${key} needs a value.` };
    terms.push({ key, op, value });
  }
  return { terms };
}

/** Does a span (with the facts of its trace's root) satisfy the terms? */
export function matchSpan(s: Span, root: { method: string; route: string; path: string }, terms: Term[]): boolean {
  const lc = (x: string) => x.toLowerCase();
  return terms.every((t) => {
    const v = lc(t.value);
    switch (t.key) {
      case undefined: return [s.name, root.route, root.path].some((x) => lc(x).includes(v));
      case "duration": return t.op === ">" ? s.duration_ms > Number(t.value) : s.duration_ms < Number(t.value);
      case "span": return lc(s.name).includes(v);
      case "route": return lc(root.route).includes(v);
      case "path": return lc(root.path).includes(v);
      case "service": return lc(s.service) === v;
      case "method": return lc(root.method) === v;
      case "kind": return s.kind === v;
      case "status": return s.status === v;
      case "trace": return s.trace_id.startsWith(v);
      default: return false;
    }
  });
}

/** Spans with their depth, in tree order (a span before its children, children by start time). */
export function spanTree(spans: Span[]): { span: Span; depth: number }[] {
  const kids = new Map<string | null, Span[]>();
  for (const s of spans) kids.set(s.parent_id, [...(kids.get(s.parent_id) ?? []), s]);
  for (const list of kids.values()) list.sort((a, b) => a.start - b.start);
  const out: { span: Span; depth: number }[] = [];
  const walk = (parent: string | null, depth: number) => {
    for (const s of kids.get(parent) ?? []) {
      out.push({ span: s, depth });
      walk(s.span_id, depth + 1);
    }
  };
  walk(null, 0);
  // Spans whose parent is not in the trace (an incomplete trace) still show, at the top.
  const seen = new Set(out.map((x) => x.span.span_id));
  for (const s of spans) if (!seen.has(s.span_id)) out.push({ span: s, depth: 0 });
  return out;
}
