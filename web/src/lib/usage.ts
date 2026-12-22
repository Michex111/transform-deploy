import type { UsageHistory } from "@/api/types";
import { bytes, number } from "./format";

export type UsageRow = UsageHistory["items"][number];

/** What is metered over time, in the order it is listed. */
export const PRODUCTS = [
  { id: "requests", label: "Edge Requests", field: "requests", format: (n: number) => number(n) },
  { id: "transfer-out", label: "Data Transfer Out", field: "bytes_out", format: (n: number) => bytes(n) },
  { id: "transfer-in", label: "Data Transfer In", field: "bytes_in", format: (n: number) => bytes(n) },
  { id: "build-minutes", label: "Build Minutes", field: "build_minutes", format: (n: number) => `${number(Math.round(n * 10) / 10)} min` },
  { id: "instance-hours", label: "Instance Hours", field: "instance_hours", format: (n: number) => `${number(n)} h` },
  { id: "memory", label: "Memory", field: "memory_gb_hours", format: (n: number) => `${number(Math.round(n * 100) / 100)} GB-h` },
] as const;
export type Product = (typeof PRODUCTS)[number];

export const total = (rows: UsageRow[], p: Product) => rows.reduce((a, r) => a + r[p.field], 0);

/** One point per day of the range, oldest first, days without use included. */
export function daily(rows: UsageRow[], p: Product, days: number, now = new Date()): { t: number; v: number }[] {
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  const by = new Map<string, number>();
  for (const r of rows) by.set(r.day, (by.get(r.day) ?? 0) + r[p.field]);
  return Array.from({ length: days }, (_, i) => {
    const d = new Date(today - (days - 1 - i) * 86_400_000);
    return { t: d.getTime() / 1000, v: by.get(d.toISOString().slice(0, 10)) ?? 0 };
  });
}
