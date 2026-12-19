import { useState } from "react";
import { useCancelDeployment, useCreateDeployment } from "@/api/service";
import type { Deployment } from "@/api/types";
import { ConfirmDialog } from "@/components/ui/confirm";
import { toast } from "@/components/ui/toaster";
import { atLeast, useRole } from "@/lib/roles";

type Kind = "redeploy" | "rollback" | "promote" | "cancel";
interface Pending { kind: Kind; d: Deployment }
export interface DeploymentActions {
  redeploy?: () => void;
  switchTo?: { label: string; run: () => void };
  cancel?: () => void;
}

const sha7 = (d: Deployment) => d.sha.slice(0, 7);
const COPY: Record<Kind, (d: Deployment, env: string) => { title: string; text: string; label: string; tone?: "danger" }> = {
  redeploy: (d) => ({ title: `Redeploy ${sha7(d)}?`, text: "Redeploys the running release with the current environment variables.", label: "Redeploy" }),
  rollback: (d) => ({ title: `Roll back to ${sha7(d)}?`, text: "Serves this earlier release again. Nothing is rebuilt, so it takes effect right away.", label: "Roll Back" }),
  promote: (d, env) => ({ title: `Promote ${sha7(d)}?`, text: `Makes this release the one serving ${env}.`, label: "Promote" }),
  cancel: () => ({ title: "Cancel this deployment?", text: "Stops it before it finishes. The release that is running stays live.", label: "Cancel Deployment", tone: "danger" }),
};

/**
 * What a person may do to a deployment of a service, and the confirm dialog that carries it out. `all` is the service's
 * deployments, newest first: a release older than the live one is a rollback, a newer one a promotion.
 */
export function useDeploymentActions(org: string, service: { id: string; environment_name: string; current_deployment_id?: string | null } | undefined, all: Deployment[]) {
  const developer = atLeast(useRole(org), "developer");
  const create = useCreateDeployment(org, service?.id);
  const cancel = useCancelDeployment(org);
  const [pending, setPending] = useState<Pending>();

  const currentId = service?.current_deployment_id;
  const currentIdx = all.findIndex((d) => d.id === currentId);
  const current = all[currentIdx];

  const forDeployment = (d: Deployment): DeploymentActions => {
    if (!developer) return {};
    const isCurrent = d.id === currentId;
    const switchable = (d.status === "succeeded" || d.status === "superseded") && !isCurrent && d.build_id !== current?.build_id;
    const earlier = currentIdx >= 0 && all.findIndex((x) => x.id === d.id) > currentIdx; // by id: `d` may come from another query
    return {
      redeploy: isCurrent ? () => setPending({ kind: "redeploy", d }) : undefined,
      switchTo: switchable ? { label: earlier ? "Instant Rollback" : "Promote", run: () => setPending({ kind: earlier ? "rollback" : "promote", d }) } : undefined,
      cancel: d.status === "pending" || d.status === "in_progress" ? () => setPending({ kind: "cancel", d }) : undefined,
    };
  };

  async function run() {
    if (!pending) return;
    const { kind, d } = pending;
    // A failure throws; the dialog stays open and shows the API's message.
    if (kind === "cancel") await cancel.mutateAsync(d.id);
    else if (kind === "redeploy") await create.mutateAsync({});
    else await create.mutateAsync({ build_id: d.build_id });
    toast.success({ redeploy: "Redeploying", rollback: `Rolled back to ${sha7(d)}`, promote: `Promoted ${sha7(d)}`, cancel: "Deployment canceled" }[kind]);
  }

  const copy = pending ? COPY[pending.kind](pending.d, service?.environment_name ?? "") : undefined;
  const dialog = <ConfirmDialog open={!!pending} onOpenChange={(o) => !o && setPending(undefined)} title={copy?.title ?? ""} description={copy?.text} confirmLabel={copy?.label} tone={copy?.tone} onConfirm={run} />;
  return { forDeployment, dialog, developer };
}
