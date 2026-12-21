import { format } from "date-fns";

/** `9s`, `1m 12s`, `2h 3m`. */
export function duration(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

export function durationBetween(start?: string | null, end?: string | null, now = Date.now()): string | undefined {
  if (!start) return undefined;
  return duration((end ? Date.parse(end) : now) - Date.parse(start));
}

/** Relative under a day ("12m ago", "in 3h"), "May 15" within the year, else with the year. */
export function when(iso: string, now = new Date()): string {
  const d = new Date(iso);
  const sec = Math.round((now.getTime() - d.getTime()) / 1000);
  if (sec <= -60) { // a moment that has not come yet: a renewal, an expiry
    if (sec > -3600) return `in ${Math.floor(-sec / 60)}m`;
    if (sec > -86400) return `in ${Math.floor(-sec / 3600)}h`;
    return format(d, d.getFullYear() === now.getFullYear() ? "MMM d" : "MMM d, yyyy");
  }
  if (sec < 60) return "just now";
  if (sec < 3600) return `${Math.floor(sec / 60)}m ago`;
  if (sec < 86400) return `${Math.floor(sec / 3600)}h ago`;
  return format(d, d.getFullYear() === now.getFullYear() ? "MMM d" : "MMM d, yyyy");
}

export const shortSha = (sha: string) => sha.slice(0, 7);

/** `15:03:43.181`, in local time, for log rows. */
export function logTime(iso: string): string {
  return format(new Date(iso), "HH:mm:ss.SSS");
}

export function bytes(n: number): string {
  const u = ["B", "kB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1000 && i < u.length - 1) {
    v /= 1000;
    i++;
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1).replace(/\.0$/, "")}${u[i]}`;
}

export function number(n: number, unit?: string): string {
  if (n === 0 && unit && unit !== "bytes" && unit !== "bytes_per_second" && unit !== "seconds") return unit === "percent" ? "0%" : unit === "per_second" ? "0/s" : "0";
  switch (unit) {
    case "percent":
      return `${n.toFixed(n < 10 ? 1 : 0)}%`;
    case "bytes":
      return bytes(n);
    case "bytes_per_second":
      return `${bytes(n)}/s`;
    case "per_second":
      return `${n < 10 ? n.toFixed(1) : Math.round(n)}/s`;
    case "seconds":
      return n < 1 ? `${Math.round(n * 1000)}ms` : `${n.toFixed(1)}s`;
    default:
      return Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(n);
  }
}

/** Sizes the way plans and instance types name them: 512 MB means 512 MiB, 20 GB means 20 GiB. */
export const binarySize = (n: number) => (n >= 2 ** 30 ? `${+(n / 2 ** 30).toFixed(1)} GB` : `${Math.round(n / 2 ** 20)} MB`);
