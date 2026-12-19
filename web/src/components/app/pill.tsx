import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

// Environment pill: outlined by default, solid blue when it is the current deployment.
export function Pill({ solid, className, ...p }: HTMLAttributes<HTMLSpanElement> & { solid?: boolean }) {
  return (
    <span
      className={cn(
        "inline-flex h-6 items-center rounded-full px-2.5 text-xs font-medium",
        solid ? "bg-blue text-white" : "shadow-[0_0_0_1px_var(--ds-alpha-400)]",
        className,
      )}
      {...p}
    />
  );
}
