import { Moon } from "lucide-react";
import { ApiError } from "@/api/client";
import { useInstances, useWake } from "@/api/service";
import type { ServiceEnv } from "@/api/types";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toaster";
import { when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";

/** Shown above a sleeping service's pages: since when, how fast it wakes, and a way to wake it now. */
export function SleepBanner({ org, se }: { org: string; se: ServiceEnv }) {
  const sleep = useInstances(org, se.sleeping ? se.id : undefined).data?.sleep;
  const wake = useWake(org, se.id);
  const developer = atLeast(useRole(org), "developer");
  if (!se.sleeping) return null;
  return (
    <div role="status" aria-label="Sleeping" className="mb-4 flex flex-wrap items-center gap-3 rounded-md bg-surface px-4 py-3 shadow-card">
      <Moon className="size-4 shrink-0 text-muted" strokeWidth={1.5} aria-hidden />
      <span className="min-w-0 flex-1">
        <span className="font-medium">Sleeping</span>{se.slept_at && <> since {when(se.slept_at)}</>}. It wakes on the next request{sleep?.wake_p50_ms != null && <>, typically in {sleep.wake_p50_ms} ms</>}.
      </span>
      {developer && (
        <Button
          size="sm"
          variant="secondary"
          disabled={wake.isPending}
          onClick={() => wake.mutate(undefined, { onSuccess: (r) => toast.success(`Woke in ${r.woke_in_ms} ms`), onError: (e) => toast.error(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't wake it.") })}
        >
          Wake now
        </Button>
      )}
    </div>
  );
}
