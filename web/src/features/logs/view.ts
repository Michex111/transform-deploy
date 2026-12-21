import { useEffect, useState } from "react";

export interface LogView {
  /** Show times in UTC rather than local time. */
  utc: boolean;
  /** Wrap long lines instead of cutting them off. */
  wrap: boolean;
  /** Tighter rows. */
  dense: boolean;
}
const KEY = "logs-view";
const DEFAULT: LogView = { utc: false, wrap: true, dense: false };

/** How the log table is drawn (kept in the browser, shared by every Logs page). */
export function useLogView(): [LogView, (patch: Partial<LogView>) => void] {
  const [view, setView] = useState<LogView>(() => {
    try {
      return { ...DEFAULT, ...(JSON.parse(localStorage.getItem(KEY) ?? "{}") as Partial<LogView>) };
    } catch {
      return DEFAULT;
    }
  });
  useEffect(() => localStorage.setItem(KEY, JSON.stringify(view)), [view]);
  return [view, (patch) => setView((v) => ({ ...v, ...patch }))];
}

/** `HH:mm:ss.SSS` in local time, or in UTC. */
export function stamp(iso: string | undefined, utc: boolean): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  if (utc) return d.toISOString().slice(11, 23);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}
