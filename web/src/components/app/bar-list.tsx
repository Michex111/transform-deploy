import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface BarRow {
  key: string;
  label: ReactNode;
  value: number;
  /** What to show for the value (defaults to the number). */
  display?: string;
  icon?: ReactNode;
}

/**
 * Rows whose background is a tinted bar as long as the value is relative to the largest row (Pages, Referrers, Countries).
 * With `onSelect` each row is a button (it adds a filter).
 */
export function BarList({ rows, valueLabel, onSelect, empty = "No data" }: { rows: BarRow[]; valueLabel?: string; onSelect?: (r: BarRow) => void; empty?: ReactNode }) {
  const max = Math.max(1, ...rows.map((r) => r.value));
  return (
    <div>
      {valueLabel && <div className="mb-1 flex justify-end px-3 text-xs font-medium uppercase tracking-wide text-muted">{valueLabel}</div>}
      {rows.length === 0 && <div className="px-3 py-6 text-center text-muted">{empty}</div>}
      <ul>
        {rows.map((r) => {
          const inner = (
            <>
              <span aria-hidden className="absolute inset-y-0 left-0 rounded-md bg-blue/10" style={{ width: `${Math.max(2, (r.value / max) * 100)}%` }} />
              <span className="relative flex min-w-0 items-center gap-2 truncate">{r.icon}{r.label}</span>
              <span className="num relative font-medium">{r.display ?? r.value}</span>
            </>
          );
          const cls = "relative flex h-9 w-full items-center justify-between gap-3 px-3 text-left";
          return (
            <li key={r.key} className="my-0.5">
              {onSelect ? <button onClick={() => onSelect(r)} className={cn(cls, "rounded-md hover:bg-hover/60")}>{inner}</button> : <div className={cls}>{inner}</div>}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
