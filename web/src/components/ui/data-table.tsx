import { ArrowDown, ArrowUp, ChevronsUpDown } from "lucide-react";
import { useMemo, useState, type KeyboardEvent, type ReactNode } from "react";
import { LoadError, type Loadable } from "@/components/app/load-error";
import { NavLink } from "@/components/app/nav-link";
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

export interface DataTableProps<T> {
  columns: Column<T>[];
  rows: T[];
  getKey: (r: T) => string;
  loading?: boolean;
  empty?: ReactNode;
  onRowClick?: (r: T) => void;
  /** Where a row leads: its first cell becomes a real link (middle-click, copy link). */
  rowHref?: (r: T) => string;
  /** No card around it (it sits inside another card). */
  bare?: boolean;
  /** Show only this page, cut after sorting so that sorting covers every row. */
  page?: { index: number; size: number };
  /** The query behind the rows: a failed load shows the error and Retry in place of `empty`. */
  query?: Loadable;
  /** What the rows are, for the error message ("projects"). */
  what?: string;
}

/** A table card: sortable headers (up/down chevrons), 48px rows, skeleton rows while loading, an empty slot. */
export function DataTable<T>({ columns, rows, getKey, loading, empty, onRowClick, rowHref, bare, page, query, what }: DataTableProps<T>) {
  const [sort, setSort] = useState<{ id: string; dir: 1 | -1 } | null>(null);
  const sorted = useMemo(() => {
    const col = columns.find((c) => c.id === sort?.id);
    if (!col?.sort || !sort) return rows;
    const f = col.sort;
    return [...rows].sort((a, b) => (f(a) < f(b) ? -1 : f(a) > f(b) ? 1 : 0) * sort.dir);
  }, [rows, sort, columns]);
  const shown = page ? sorted.slice(page.index * page.size, (page.index + 1) * page.size) : sorted;
  const error = query?.isLoadingError;
  const onKey = (r: T) => (e: KeyboardEvent<HTMLTableRowElement>) => {
    if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
    e.preventDefault();
    onRowClick!(r);
  };

  return (
    <div className={cn("overflow-x-auto", !bare && "rounded-md bg-surface shadow-card")}>
      <table className="w-full min-w-max border-collapse text-left">
        <thead>
          <tr className="border-b border-line text-muted">
            {columns.map((c) => (
              <th key={c.id} className={cn("h-10 px-2.5 font-normal xl:px-3", c.className)} aria-sort={sort?.id === c.id ? (sort.dir === 1 ? "ascending" : "descending") : undefined}>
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
                  {columns.map((c) => <td key={c.id} className="h-12 px-2.5 xl:px-3"><Skeleton className="h-4 w-24" /></td>)}
                </tr>
              ))
            : !error && shown.map((r) => (
                <tr key={getKey(r)} onClick={onRowClick ? () => onRowClick(r) : undefined} tabIndex={onRowClick && !rowHref ? 0 : undefined} onKeyDown={onRowClick && !rowHref ? onKey(r) : undefined} className={cn("border-b border-line last:border-0 focus-visible:outline-offset-[-2px]", onRowClick && "cursor-pointer hover:bg-hover/50")}>
                  {columns.map((c, i) => (
                    <td key={c.id} className={cn("h-12 px-2.5 py-1.5 xl:px-3", c.className)}>
                      {i === 0 && rowHref ? <NavLink href={rowHref(r)} onClick={(e) => e.stopPropagation()} className="block">{c.cell(r)}</NavLink> : c.cell(r)}
                    </td>
                  ))}
                </tr>
              ))}
        </tbody>
      </table>
      {!loading && error && <LoadError query={query!} what={what} />}
      {!loading && !error && rows.length === 0 && empty}
    </div>
  );
}
