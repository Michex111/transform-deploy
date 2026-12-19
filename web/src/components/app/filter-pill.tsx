import { X } from "lucide-react";

/** An active filter: dashed outline, muted label, bright value, clear button. */
export function FilterPill({ label, value, onClear }: { label: string; value: string; onClear?: () => void }) {
  return (
    <span className="inline-flex h-8 items-center gap-1.5 rounded-full border border-dashed border-[var(--ds-alpha-400)] pl-3 pr-1.5">
      <span className="text-muted">{label}</span>
      <span className="font-medium">{value}</span>
      {onClear && <button aria-label={`Clear ${label} filter`} onClick={onClear} className="flex size-5 items-center justify-center rounded-full text-muted hover:bg-hover hover:text-fg">
        <X className="size-3.5" strokeWidth={1.5} />
      </button>}
    </span>
  );
}
