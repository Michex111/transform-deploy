import { useParams } from "@tanstack/react-router";
import { AlertTriangle, Rocket } from "lucide-react";
import type { ReactNode } from "react";
import { ApiError } from "@/api/client";
import { useServiceLifecycle } from "@/api/service";
import type { ServiceEnv } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { atLeast, useRole } from "@/lib/roles";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

export const problem = (e: unknown, fallback: string) => (e instanceof ApiError ? (e.detail ?? e.title) : fallback);

/**
 * The page around every service-settings page: title, loading and missing states, and the banner for a deleted service
 * (which these pages still reach, so it can be restored).
 */
export function SettingsFrame({ title, description, children }: { title: string; description: string; children: (se: ServiceEnv, ctx: { org: string; projectId: string; se: string }) => ReactNode }) {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected, missing } = useSelectedServiceEnv(org, projectId, se, true);
  const life = useServiceLifecycle(org, selected?.id);
  const admin = atLeast(useRole(org), "admin");

  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title={title} description={description} />
      {missing ? (
        <EmptyState icon={<Rocket strokeWidth={1.5} />} title="Service not found">This service or environment no longer exists. Pick another from the switcher above.</EmptyState>
      ) : !selected ? (
        <Skeleton className="h-48" />
      ) : (
        <>
          {selected.deleted && (
            <div role="status" className="flex items-center gap-3 rounded-md bg-red/10 px-4 py-3 text-red">
              <AlertTriangle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden />
              <span className="flex-1">This service is deleted. Pushes no longer deploy it; its history is kept.</span>
              {admin && (
                <Button variant="secondary" disabled={life.restore.isPending} onClick={() => life.restore.mutate(undefined, { onSuccess: () => toast.success(`Restored ${selected.service_name}`), onError: (e) => toast.error(problem(e, "Couldn't restore.")) })}>Restore</Button>
              )}
            </div>
          )}
          {children(selected, { org, projectId, se })}
        </>
      )}
    </div>
  );
}
