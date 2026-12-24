import { get } from "@/api/client";
import type { AuditEntry } from "@/api/types";

/** A cell of a CSV file. A leading =, +, - or @ is defused so that a spreadsheet does not run it. */
export function csvCell(value: string): string {
  const v = /^[=+\-@\t\r]/.test(value) ? `'${value}` : value;
  return /[",\n\r]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
}

export function auditCsv(entries: AuditEntry[]): string {
  const head = ["time", "actor", "actor_kind", "action", "target_kind", "target_id", "details"];
  const rows = entries.map((a) => [a.created_at, a.actor_name ?? "", a.actor_kind, a.action, a.target_kind, a.target_id, JSON.stringify(a.metadata)]);
  return [head, ...rows].map((r) => r.map(csvCell).join(",")).join("\n") + "\n";
}

/** Every entry, page by page (up to 10,000, the newest first). */
export async function fetchAudit(org: string): Promise<AuditEntry[]> {
  const all: AuditEntry[] = [];
  let cursor: string | undefined;
  do {
    const page = await get<{ items: AuditEntry[]; next_cursor?: string | null }>(`/api/v1/orgs/${encodeURIComponent(org)}/audit?limit=100${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`);
    all.push(...page.items);
    cursor = page.next_cursor ?? undefined;
  } while (cursor && all.length < 10_000);
  return all;
}

export function downloadCsv(name: string, text: string) {
  if (typeof URL.createObjectURL !== "function") return;
  const url = URL.createObjectURL(new Blob([text], { type: "text/csv" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}
