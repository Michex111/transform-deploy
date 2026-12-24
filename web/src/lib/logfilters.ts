/** The log filters that live in the URL, shared by the Logs page and the sidebar's Logs panel. */
export interface LogSearch {
  q?: string;
  level?: string;
  stream?: string;
  /** One instance number. */
  instance?: string;
  /** A deployment id (the deployment's own Logs tab fixes it from the path instead). */
  deployment?: string;
  /** A rolling window: 15m, 1h or 24h back from now. */
  range?: string;
  /** A fixed window in Unix seconds (set by dragging over the histogram). */
  since?: string;
  until?: string;
}

export const RANGES = [
  { value: "15m", label: "Last 15 minutes", seconds: 15 * 60 },
  { value: "1h", label: "Last hour", seconds: 60 * 60 },
  { value: "24h", label: "Last 24 hours", seconds: 24 * 60 * 60 },
] as const;

/** The server-side part of the filters: what the API narrows by (level and stream are applied on what comes back). */
export interface LogQuery {
  q: string;
  instance?: number;
  deploymentId?: string;
  range?: string;
  since?: number;
  until?: number;
}

const int = (s?: string) => (s && /^\d+$/.test(s) ? Number(s) : undefined);

export function logQuery(s: LogSearch, deploymentId?: string): LogQuery {
  return { q: s.q ?? "", instance: int(s.instance), deploymentId: deploymentId ?? s.deployment, range: s.range, since: int(s.since), until: int(s.until) };
}

/** Turn a rolling range into Unix seconds as of `nowMs`; a fixed window passes through. */
export function resolveWindow(o: Pick<LogQuery, "range" | "since" | "until">, nowMs = Date.now()): { since?: number; until?: number } {
  const r = RANGES.find((x) => x.value === o.range);
  if (r) return { since: Math.floor(nowMs / 1000) - r.seconds };
  return { since: o.since, until: o.until };
}

export const hasWindow = (s: LogSearch) => !!(s.range || s.since || s.until);

/** The filters that are set, for the panel's Reset button and the page's "no match" message. */
export const filtersSet = (s: LogSearch) => !!(s.level || s.stream || s.instance || s.deployment || hasWindow(s));
