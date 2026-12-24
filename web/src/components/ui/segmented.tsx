import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import { onArrowKeys } from "@/lib/roving";

export interface SegOption<T extends string> {
  value: T;
  label: string;
  icon?: ReactNode;
}

/** A small radio group drawn as joined buttons; icon-only when `iconOnly` (labels become aria-labels). */
export function Segmented<T extends string>({ value, onChange, options, label, iconOnly, fill, className }: { value: T; onChange: (v: T) => void; options: SegOption<T>[]; label: string; iconOnly?: boolean; fill?: boolean; className?: string }) {
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={onArrowKeys} className={cn(fill ? "flex w-full" : "inline-flex", "rounded-md bg-surface p-0.5 shadow-[0_0_0_1px_var(--ds-alpha-400)]", className)}>
      {options.map((o) => (
        <button
          key={o.value}
          role="radio"
          aria-checked={o.value === value}
          tabIndex={o.value === value ? 0 : -1}
          aria-label={iconOnly ? o.label : undefined}
          onClick={() => onChange(o.value)}
          className={cn(cn("inline-flex h-7 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-[5px] px-2 text-[13px] [&_svg]:size-4", fill && "flex-1 px-1 text-xs"), o.value === value ? "bg-active text-fg" : "text-muted hover:text-fg")}
        >
          {o.icon}
          {!iconOnly && o.label}
        </button>
      ))}
    </div>
  );
}
