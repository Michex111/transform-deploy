import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

// Loading is skeletons in the exact geometry of what will load; no spinners.
export function Skeleton({ className, ...p }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("animate-pulse rounded-md bg-active", className)} {...p} />;
}
