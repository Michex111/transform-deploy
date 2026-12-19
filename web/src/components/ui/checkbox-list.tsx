import { cn } from "@/lib/cn";

export interface CheckItem {
  value: string;
  label: string;
  count?: number;
  dot?: string; // CSS color
}

/** A ringed list of 36px rows: checkbox, optional colored dot, label, gray count pill (the log filter groups). */
export function CheckboxList({ items, selected, onToggle, label, className }: { items: CheckItem[]; selected: string[]; onToggle: (value: string) => void; label: string; className?: string }) {
  return (
    <div role="group" aria-label={label} className={cn("overflow-hidden rounded-md bg-surface shadow-[0_0_0_1px_var(--ds-alpha-200)]", className)}>
      {items.map((it) => (
        <label key={it.value} className="flex h-9 cursor-pointer items-center gap-2.5 border-b border-line px-2.5 last:border-0 hover:bg-hover">
          <input type="checkbox" className="size-4 accent-[var(--ds-blue-700)]" checked={selected.includes(it.value)} onChange={() => onToggle(it.value)} />
          {it.dot && <span aria-hidden className="size-1.5 rounded-full" style={{ background: it.dot }} />}
          <span className="flex-1 truncate text-muted">{it.label}</span>
          {it.count !== undefined && <span className="num inline-flex h-5 min-w-6 items-center justify-center rounded-full bg-active px-1.5 text-xs text-muted">{it.count}</span>}
        </label>
      ))}
    </div>
  );
}
