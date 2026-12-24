import { cn } from "@/lib/cn";
import { onArrowKeys } from "@/lib/roving";

export interface RadioCardOption<T extends string> {
  value: T;
  title: string;
  description: string;
}

/** Option cards in a row; the selected one is tinted blue (the env var "Secret / Config" picker). */
export function RadioCards<T extends string>({ value, onChange, options, label }: { value: T; onChange: (v: T) => void; options: RadioCardOption<T>[]; label: string }) {
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={onArrowKeys} className="grid gap-3 sm:grid-cols-2">
      {options.map((o) => {
        const on = o.value === value;
        return (
          <button
            key={o.value}
            role="radio"
            aria-checked={on}
            tabIndex={on ? 0 : -1}
            onClick={() => onChange(o.value)}
            className={cn("flex items-start justify-between gap-3 rounded-md p-3 text-left transition-colors", on ? "bg-blue/10 shadow-[0_0_0_1px_var(--ds-blue-700)]" : "bg-surface shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover")}
          >
            <span>
              <span className={cn("block font-medium", on && "text-blue-text")}>{o.title}</span>
              <span className="mt-1 block text-muted">{o.description}</span>
            </span>
            <span aria-hidden className={cn("mt-1 size-4 shrink-0 rounded-full", on ? "bg-blue shadow-[inset_0_0_0_4px_var(--ds-bg-100)] ring-1 ring-[var(--ds-blue-700)]" : "ring-1 ring-[var(--ds-alpha-400)]")} />
          </button>
        );
      })}
    </div>
  );
}
