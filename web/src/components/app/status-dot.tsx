import { cn } from "@/lib/cn";

export type Status = "ready" | "building" | "queued" | "error" | "canceled";

const TONE: Record<Status, { dot: string; label: string }> = {
  ready: { dot: "bg-teal", label: "Ready" },
  building: { dot: "bg-amber", label: "Building" },
  queued: { dot: "bg-[var(--ds-gray-600)]", label: "Queued" },
  error: { dot: "bg-red", label: "Error" },
  canceled: { dot: "bg-[var(--ds-gray-600)]", label: "Canceled" },
};

// An 8px dot plus the word, never color alone.
export function StatusDot({ status, label, className }: { status: Status; label?: string; className?: string }) {
  const t = TONE[status];
  return (
    <span className={cn("inline-flex items-center gap-2 text-sm", className)}>
      <span aria-hidden className={cn("size-2 rounded-full", t.dot, status === "building" && "animate-pulse")} />
      {label ?? t.label}
    </span>
  );
}
