import { Outlet, useParams, useRouter } from "@tanstack/react-router";
import { ScrollText } from "lucide-react";
import { ApiError } from "@/api/client";
import { useDeployment } from "@/api/hooks";
import { EmptyState } from "@/components/app/empty-state";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { PillTabs } from "@/components/ui/tabs";
import { paths } from "@/lib/paths";
import { useServiceType } from "@/lib/service-type";

/** The frame of one deployment: a full-width tab strip (Deployment, Logs, Instances, Source) over the tab's page. */
export function DeploymentLayout() {
  const { org = "", projectId = "", se = "", deploymentId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const router = useRouter();
  const dq = useDeployment(org, deploymentId);
  const isStatic = useServiceType(org, projectId, se) === "static"; // served as files: it writes no logs and runs nowhere
  const base = paths.deployment(org, projectId, se, deploymentId);

  return (
    <div>
      <h1 className="sr-only">Deployment {deploymentId}</h1>
      <div className="border-b border-line px-6 py-2">
        <PillTabs label="Deployment sections" tabs={[
          { label: "Deployment", href: base, exact: true },
          ...(isStatic ? [] : [{ label: "Logs", href: paths.deploymentTab(org, projectId, se, deploymentId, "logs") }, { label: "Instances", href: paths.deploymentTab(org, projectId, se, deploymentId, "instances") }]),
          { label: "Source", href: paths.deploymentTab(org, projectId, se, deploymentId, "source") },
        ]} />
      </div>
      {dq.isError ? (
        <div className="mx-auto max-w-5xl p-6">
          <EmptyState icon={<ScrollText />} title={dq.error instanceof ApiError && dq.error.status === 404 ? "Deployment not found" : "Couldn't load this deployment"} action={<Button onClick={() => router.history.push(paths.deployments(org, projectId, se))}>Back to deployments</Button>}>
            {(dq.error as Error).message}
          </EmptyState>
        </div>
      ) : !dq.data ? (
        <div className="mx-auto max-w-5xl space-y-4 p-6"><Skeleton className="h-9 w-72" /><Skeleton className="h-64" /><Skeleton className="h-40" /></div>
      ) : (
        <Outlet />
      )}
    </div>
  );
}
