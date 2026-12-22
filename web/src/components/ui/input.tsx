import { useContext, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { FieldContext } from "./field-context";

/** 36px field on the card surface with a ring edge; focus turns the ring blue. `left`/`right` sit inside the field. */
export function Input({ className, left, right, wrapperClassName, ...p }: ComponentProps<"input"> & { left?: ReactNode; right?: ReactNode; wrapperClassName?: string }) {
  const field = useContext(FieldContext);
  return (
    <label
      className={cn(
        "flex h-9 items-center gap-2 rounded-md bg-surface px-3 shadow-[0_0_0_1px_var(--ds-alpha-400)] transition-shadow focus-within:shadow-[0_0_0_1px_var(--ds-blue-700),0_0_0_4px_color-mix(in_srgb,var(--ds-blue-700)_25%,transparent)]",
        wrapperClassName,
      )}
    >
      {left && <span className="text-faint [&_svg]:size-4">{left}</span>}
      <input className={cn("min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint", className)} {...p} id={p.id ?? field?.id} aria-invalid={p["aria-invalid"] ?? (field?.invalid || undefined)} aria-describedby={p["aria-describedby"] ?? field?.describedBy} />
      {right}
    </label>
  );
}
