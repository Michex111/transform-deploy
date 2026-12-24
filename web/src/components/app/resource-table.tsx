import { ChevronDown, ChevronLeft, ChevronRight, Search } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";
import type { Loadable } from "@/components/app/load-error";
import { Button } from "@/components/ui/button";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import { Sparkline } from "./sparkline";

/** A gray value pill with an optional trend line beside it: the numeric cell of a resource table. */
export function PillCell({ value, series }: { value: ReactNode; series?: number[] }) {
  return (
    <span className="inline-flex h-7 w-28 items-center gap-1 rounded-md bg-active px-2">
      <span className="num font-medium">{value}</span>
      {series && <span className="h-6 min-w-0 flex-1 overflow-hidden [&>div]:!h-6"><Sparkline data={series.map((v) => ({ v }))} dataKey="v" /></span>}
    </span>
  );
}

export interface GroupBy {
  options: { value: string; label: string }[];
  value: string;
  onChange: (v: string) => void;
  /** How many options show as pills; the rest go under a ⌄ menu. */
  pills?: number;
}

const SIZES = [10, 25, 50];

/**
 * The table card of the observability pages: an optional group-by switcher and a full-width search above it, sortable
 * headers, a › on rows that drill down, and a footer ("Show 10 ⌄" on the left, "1 of 3 ‹ ›" on the right).
 */
export function ResourceTable<T>({ columns, rows, getKey, search, groupBy, onRowClick, loading, empty, query, what }: { columns: Column<T>[]; rows: T[]; getKey: (r: T) => string; search?: { placeholder: string; text: (r: T) => string }; groupBy?: GroupBy; onRowClick?: (r: T) => void; loading?: boolean; empty?: ReactNode; query?: Loadable; what?: string }) {
  const [q, setQ] = useState("");
  const [size, setSize] = useState(10);
  const [page, setPage] = useState(0);
  const filtered = useMemo(() => (search && q ? rows.filter((r) => search.text(r).toLowerCase().includes(q.toLowerCase())) : rows), [rows, q, search]);
  const pages = Math.max(1, Math.ceil(filtered.length / size));
  const at = Math.min(page, pages - 1);
  const cols: Column<T>[] = onRowClick ? [...columns, { id: "go", header: "", className: "w-10", cell: () => <ChevronRight aria-hidden className="size-4 text-muted" strokeWidth={1.5} /> }] : columns;
  const pills = groupBy ? groupBy.options.slice(0, groupBy.pills ?? 3) : [];
  const rest = groupBy ? groupBy.options.slice(groupBy.pills ?? 3) : [];
  return (
    <div>
      <div className="mb-2 flex flex-wrap gap-2">
        {groupBy && (
          <div role="radiogroup" aria-label="Group by" className="flex items-center rounded-md bg-surface p-0.5 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
            {pills.map((o) => (
              <button key={o.value} role="radio" aria-checked={o.value === groupBy.value} onClick={() => groupBy.onChange(o.value)} className={cn("h-7 rounded-[5px] px-3 text-[13px]", o.value === groupBy.value ? "bg-active font-medium" : "text-muted hover:text-fg")}>{o.label}</button>
            ))}
            {rest.length > 0 && (
              <Menu>
                <MenuTrigger asChild><button aria-label="More group-by options" className={cn("h-7 rounded-[5px] px-2 text-[13px]", rest.some((o) => o.value === groupBy.value) ? "bg-active font-medium" : "text-muted hover:text-fg")}><span className="inline-flex items-center gap-1">{rest.find((o) => o.value === groupBy.value)?.label ?? "More"}<ChevronDown className="size-3.5" strokeWidth={1.5} /></span></button></MenuTrigger>
                <MenuContent align="start">{rest.map((o) => <MenuItem key={o.value} onSelect={() => groupBy.onChange(o.value)}>{o.label}</MenuItem>)}</MenuContent>
              </Menu>
            )}
          </div>
        )}
        {search && <Input aria-label="Search" placeholder={search.placeholder} left={<Search strokeWidth={1.5} />} value={q} onChange={(e) => { setQ(e.target.value); setPage(0); }} wrapperClassName="min-w-40 flex-1" />}
      </div>
      <div className="overflow-hidden rounded-md bg-surface shadow-card">
        <DataTable bare columns={cols} rows={filtered} page={{ index: at, size }} getKey={getKey} loading={loading} empty={empty} onRowClick={onRowClick} query={query} what={what} />
        <div className="flex h-12 items-center justify-between border-t border-line px-3">
          <Menu>
            <MenuTrigger asChild><Button variant="ghost" size="sm">Show {size}<ChevronDown strokeWidth={1.5} /></Button></MenuTrigger>
            <MenuContent align="start">{SIZES.map((n) => <MenuItem key={n} onSelect={() => { setSize(n); setPage(0); }}>{n}</MenuItem>)}</MenuContent>
          </Menu>
          <div className="flex items-center gap-2 text-muted">
            <span className="num">{at + 1} of {pages}</span>
            <Button variant="secondary" size="icon" aria-label="Previous page" disabled={at === 0} onClick={() => setPage(at - 1)}><ChevronLeft strokeWidth={1.5} /></Button>
            <Button variant="secondary" size="icon" aria-label="Next page" disabled={at >= pages - 1} onClick={() => setPage(at + 1)}><ChevronRight strokeWidth={1.5} /></Button>
          </div>
        </div>
      </div>
    </div>
  );
}
