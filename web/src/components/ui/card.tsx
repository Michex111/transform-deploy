import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

// A card is a ring shadow, not a border; headers are 48px, bodies pad 16px.
export function Card({ className, ...p }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("rounded-md bg-surface shadow-card", className)} {...p} />;
}
export function CardHeader({ className, ...p }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex min-h-12 flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-2", className)} {...p} />;
}
export function CardTitle({ className, ...p }: HTMLAttributes<HTMLHeadingElement>) {
  return <h3 className={cn("text-sm font-semibold tracking-[var(--tracking-ui)]", className)} {...p} />;
}
export function CardBody({ className, ...p }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("px-4 pb-4", className)} {...p} />;
}
