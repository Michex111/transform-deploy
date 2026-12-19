import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

export function Kbd({ className, ...p }: HTMLAttributes<HTMLElement>) {
  return (
    <kbd
      className={cn(
        "inline-flex h-5 min-w-5 items-center justify-center rounded-sm bg-hover px-1 font-sans text-xs font-medium text-muted shadow-[0_0_0_1px_var(--ds-alpha-200)]",
        className,
      )}
      {...p}
    />
  );
}
