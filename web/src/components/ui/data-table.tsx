import { ArrowDown, ArrowUp, ChevronsUpDown } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { Skeleton } from "./skeleton";

export interface Column<T> {
  id: string;
  header: string;
  cell: (row: T) => ReactNode;
  /** Makes the header sortable: the value to compare. */
  sort?: (row: T) => string | number;
  className?: string;
}

/** A table card: sortable headers (up/down chevrons), 48px rows, skeleton rows while loading, an empty slot. */
export function DataTable<T>({ columns, rows, getKey, loading, empty, onRowClick, bare }: { columns: Column<T>[]; rows: T[]; getKey: (r: T) => string; loading?: boolean; empty?: ReactNode; onRowClick?: (r: T) => void; /** No card around it (it sits inside another card). */ bare?: boolean }) {
  const [sort, setSort] = useState<{ id: string; dir: 1 | -1 } | null>(null);
  const sorted = useMemo(() => {
    const col = columns.find((c) => c.id === sort?.id);
    if (!col?.sort || !sort) return rows;
    const f = col.sort;
    return [...rows].sort((a, b) => (f(a) < f(b) ? -1 : f(a) > f(b) ? 1 : 0) * sort.dir);
  }, [rows, sort, columns]);

  return (
    <div className={cn("overflow-x-auto", !bare && "rounded-md bg-surface shadow-card")}>
      <table className="w-full min-w-max border-collapse text-left">
        <thead>
          <tr className="border-b border-line text-muted">
            {columns.map((c) => (
              <th key={c.id} className={cn("h-10 px-3 font-normal", c.className)} aria-sort={sort?.id === c.id ? (sort.dir === 1 ? "ascending" : "descending") : undefined}>
                {c.sort ? (
                  <button className="inline-flex items-center gap-1 hover:text-fg" onClick={() => setSort(sort?.id === c.id ? (sort.dir === 1 ? { id: c.id, dir: -1 } : null) : { id: c.id, dir: 1 })}>
                    {c.header}
                    {sort?.id === c.id ? sort.dir === 1 ? <ArrowUp className="size-3.5" strokeWidth={1.5} /> : <ArrowDown className="size-3.5" strokeWidth={1.5} /> : <ChevronsUpDown className="size-3.5" strokeWidth={1.5} />}
                  </button>
                ) : (
                  c.header
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {loading
            ? [0, 1, 2].map((i) => (
                <tr key={i} className="border-b border-line last:border-0">
                  {columns.map((c) => <td key={c.id} className="h-12 px-3"><Skeleton className="h-4 w-24" /></td>)}
                </tr>
              ))
            : sorted.map((r) => (
                <tr key={getKey(r)} onClick={onRowClick ? () => onRowClick(r) : undefined} className={cn("border-b border-line last:border-0", onRowClick && "cursor-pointer hover:bg-hover/50")}>
                  {columns.map((c) => <td key={c.id} className={cn("h-12 px-3", c.className)}>{c.cell(r)}</td>)}
                </tr>
              ))}
        </tbody>
      </table>
      {!loading && rows.length === 0 && empty}
    </div>
  );
}
