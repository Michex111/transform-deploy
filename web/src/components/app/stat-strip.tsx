import { ChevronDown, Lock } from "lucide-react";
import { useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface Stat {
  label: string;
  /** What the number is (P75, Avg, %), at the right of the label. */
  tag?: string;
  value: ReactNode;
  /** Not in the plan: the value is hidden behind a lock. */
  locked?: boolean;
}

function StatCell({ s }: { s: Stat }) {
  return (
    <div className="min-w-0 rounded-md bg-surface p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
      <div className="flex items-center justify-between gap-2 text-[13px] text-muted">
        <span className="truncate">{s.label}</span>
        {s.tag && <span>{s.tag}</span>}
      </div>
      <div className="num mt-1 flex items-center gap-1.5 text-base font-semibold">
        {s.locked ? <Lock aria-label="Not in your plan" className="size-3.5 text-muted" strokeWidth={1.5} /> : s.value}
      </div>
    </div>
  );
}

/** A row of bordered mini-cards under a chart (label, tag, value), with an optional ⌄ that shows more of them. */
export function StatStrip({ stats, more = [] }: { stats: Stat[]; more?: Stat[] }) {
  const [open, setOpen] = useState(false);
  const shown = open ? [...stats, ...more] : stats;
  return (
    <div className="rounded-md bg-surface p-3 shadow-card">
      <div className="grid gap-2 [grid-template-columns:repeat(auto-fit,minmax(150px,1fr))]">
        {shown.map((s) => <StatCell key={s.label} s={s} />)}
      </div>
      {more.length > 0 && (
        <div className="mt-2 flex justify-center">
          <button aria-expanded={open} aria-label={open ? "Show fewer metrics" : "Show more metrics"} onClick={() => setOpen(!open)} className="flex size-7 items-center justify-center rounded-full text-muted hover:bg-hover hover:text-fg">
            <ChevronDown className={cn("size-4 transition-transform", open && "rotate-180")} strokeWidth={1.5} />
          </button>
        </div>
      )}
    </div>
  );
}
