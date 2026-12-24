import { useState } from "react";
import { ApiError } from "@/api/client";
import { useCreateDeployment } from "@/api/service";
import type { Deployment } from "@/api/types";
import { Sha } from "@/components/app/commit-ref";
import { Button } from "@/components/ui/button";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { cn } from "@/lib/cn";
import { when } from "@/lib/format";
import { triggerLabel } from "@/lib/status";

/** Pick an earlier release and start serving it again. Nothing is rebuilt, so it takes effect at once. */
export function RollbackSheet({ org, serviceEnvId, candidates, messageOf, onClose }: { org: string; serviceEnvId: string; candidates: Deployment[]; messageOf: (d: Deployment) => string | undefined; onClose: () => void }) {
  const create = useCreateDeployment(org, serviceEnvId);
  const [chosen, setChosen] = useState<string>();
  const [error, setError] = useState<string>();
  const picked = candidates.find((d) => d.id === (chosen ?? candidates[0]?.id));

  async function submit() {
    if (!picked) return;
    setError(undefined);
    try {
      await create.mutateAsync({ build_id: picked.build_id });
      toast.success(`Rolled back to ${picked.sha.slice(0, 7)}`);
      onClose();
    } catch (e) {
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't roll back.");
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Instant Rollback" description="Serve an earlier release again. Nothing is rebuilt, so it takes effect right away."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!picked || create.isPending} onClick={() => void submit()}>{create.isPending ? "Rolling back…" : "Roll Back"}</Button></>}>
      <div className="space-y-4 pb-4">
        <div role="radiogroup" aria-label="Earlier deployments" className="overflow-hidden rounded-md bg-surface shadow-[0_0_0_1px_var(--ds-alpha-200)]">
          {candidates.map((d) => {
            const on = d.id === picked?.id;
            return (
              <button key={d.id} role="radio" aria-checked={on} onClick={() => setChosen(d.id)} className={cn("flex w-full items-center gap-3 border-b border-line px-3 py-2.5 text-left last:border-0 hover:bg-hover", on && "bg-blue/10 shadow-[inset_0_0_0_1px_var(--ds-blue-700)]")}>
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{messageOf(d) ?? triggerLabel(d.trigger)}</span>
                  <span className="mt-0.5 flex items-center gap-3 text-muted"><Sha sha={d.sha} /><span>{when(d.created_at)}</span></span>
                </span>
                <span aria-hidden className={cn("size-4 shrink-0 rounded-full", on ? "bg-blue shadow-[inset_0_0_0_4px_var(--ds-bg-100)] ring-1 ring-[var(--ds-blue-700)]" : "ring-1 ring-[var(--ds-alpha-400)]")} />
              </button>
            );
          })}
        </div>
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}
