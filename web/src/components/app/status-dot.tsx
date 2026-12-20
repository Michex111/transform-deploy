import { Moon } from "lucide-react";
import { cn } from "@/lib/cn";

export type Status = "ready" | "building" | "queued" | "error" | "canceled" | "sleeping";

const TONE: Record<Status, { dot: string; label: string }> = {
  ready: { dot: "bg-teal", label: "Ready" },
  building: { dot: "bg-amber", label: "Building" },
  queued: { dot: "bg-[var(--ds-gray-600)]", label: "Queued" },
  error: { dot: "bg-red", label: "Error" },
  canceled: { dot: "bg-[var(--ds-gray-600)]", label: "Canceled" },
  sleeping: { dot: "", label: "Sleeping" },
};

// An 8px dot plus the word, never color alone.
export function StatusDot({ status, label, className }: { status: Status; label?: string; className?: string }) {
  const t = TONE[status];
  return (
    <span className={cn("inline-flex items-center gap-2 text-sm", className)}>
      {status === "sleeping" ? <Moon aria-hidden className="size-3.5 text-muted" strokeWidth={1.5} /> : <span aria-hidden className={cn("size-2 rounded-full", t.dot, status === "building" && "animate-pulse")} />}
      {label ?? t.label}
    </span>
  );
}
