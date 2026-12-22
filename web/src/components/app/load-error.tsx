import { AlertTriangle } from "lucide-react";
import type { ReactNode } from "react";
import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";

/** The part of a query a page needs to tell "failed to load" apart from "there is nothing". */
export interface Loadable {
  /** Failed and there is nothing to show (a failed background refresh keeps the old data and is not this). */
  isLoadingError: boolean;
  error: unknown;
  refetch: () => unknown;
}

export const errorText = (e: unknown) => (e instanceof ApiError ? (e.detail ?? e.title) : e instanceof Error ? e.message : "Something went wrong.");

/** The thing asked for isn't there. Pages with their own "not found" message use it instead of `LoadError`. */
export const isMissing = (e: unknown) => e instanceof ApiError && e.status === 404;

/** The first of these that failed to load. */
export const failed = (...qs: (Loadable | undefined)[]) => qs.find((q) => q?.isLoadingError);

/** Shown where the data would be: what didn't load, why, and a way to try again. Never confuse this with an empty list. */
export function LoadError({ query, what = "this", className }: { query: Loadable; what?: string; className?: string }): ReactNode {
  return (
    <div role="alert" className={cn("flex flex-col items-center px-6 py-14 text-center", className)}>
      <div className="mb-4 flex size-10 items-center justify-center rounded-md bg-surface shadow-card"><AlertTriangle className="size-5 text-amber" strokeWidth={1.5} aria-hidden /></div>
      <h2 className="font-semibold">Couldn't load {what}</h2>
      <p className="mt-1 max-w-md text-muted">{errorText(query.error)}</p>
      <Button className="mt-4" onClick={() => void query.refetch()}>Retry</Button>
    </div>
  );
}

/** `LoadError` as a whole card, for pages that are not a table. */
export const LoadErrorCard = ({ query, what }: { query: Loadable; what?: string }) => (
  <div className="rounded-md bg-surface shadow-card"><LoadError query={query} what={what} /></div>
);
