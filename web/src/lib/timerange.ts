/**
 * The time ranges of the platform pages (observability, traces, firewall, cdn…). The first group is always available; the
 * others are gated by the plan (Vercel names them "Pro" and "Observability Plus"), so the control can show them locked.
 */
export type RangeGate = "pro" | "plus";
export interface TimeRangeOption {
  value: string;
  label: string;
  ms: number;
  gate?: RangeGate;
}
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
export const TIME_RANGES: TimeRangeOption[] = [
  { value: "5m", label: "Last 5 min", ms: 5 * MIN },
  { value: "15m", label: "Last 15 min", ms: 15 * MIN },
  { value: "1h", label: "Last hour", ms: HOUR },
  { value: "6h", label: "Last 6 hours", ms: 6 * HOUR },
  { value: "12h", label: "Last 12 hours", ms: 12 * HOUR },
  { value: "24h", label: "Last 24 hours", ms: DAY, gate: "pro" },
  { value: "3d", label: "Last 3 days", ms: 3 * DAY, gate: "plus" },
  { value: "7d", label: "Last 7 days", ms: 7 * DAY, gate: "plus" },
  { value: "14d", label: "Last 14 days", ms: 14 * DAY, gate: "plus" },
  { value: "30d", label: "Last 30 days", ms: 30 * DAY, gate: "plus" },
];
export const GATE_HEADINGS: Record<RangeGate, string> = { pro: "Upgrade to Pro", plus: "Observability Plus" };

/** Which gates the plan opens (`undefined` = everything open). */
export type RangeGates = Partial<Record<RangeGate, boolean>>;
export const rangeAllowed = (r: TimeRangeOption, gates?: RangeGates) => !r.gate || (gates?.[r.gate] ?? true);
export const timeRangeOf = (v?: string) => TIME_RANGES.find((r) => r.value === v);

const day = (iso?: string) => (iso ? new Date(iso).toLocaleString("en", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }) : "…");
export const timeRangeLabel = (v: string, since?: string, until?: string) => (v === "custom" ? `${day(since)} – ${day(until)}` : (timeRangeOf(v)?.label ?? "Last 12 hours"));

/** The window a range means, as epoch milliseconds. */
export function timeWindow(v: string, since?: string, until?: string, now = Date.now()): { from: number; to: number } {
  if (v === "custom" && since) return { from: Date.parse(since), to: until ? Date.parse(until) : now };
  return { from: now - (timeRangeOf(v)?.ms ?? 12 * HOUR), to: now };
}
