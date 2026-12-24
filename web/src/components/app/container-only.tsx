import { useParams } from "@tanstack/react-router";
import { Globe } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { paths } from "@/lib/paths";
import { useServiceType } from "@/lib/service-type";
import { EmptyState } from "./empty-state";
import { NavLink } from "./nav-link";

/**
 * A page only a container service has, for someone who gets to it with a static site (an old link, a typed address): what
 * a static site is, and where to look instead. No menu leads here (see lib/service-type).
 */
export function ContainerOnly({ title, children }: { title: string; children: ReactNode }) {
  const { org, projectId, se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  if (useServiceType(org, projectId, se) !== "static") return children;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <h1 className="mb-6 text-2xl font-semibold leading-8 tracking-[var(--tracking-title)]">{title}</h1>
      <Card>
        <EmptyState icon={<Globe strokeWidth={1.5} />} title="Not part of a static site" action={
          <span className="flex flex-wrap justify-center gap-2">
            <Button asChild variant="secondary"><NavLink href={paths.deployments(org!, projectId!, se!)}>Build logs</NavLink></Button>
            <Button asChild variant="secondary"><NavLink href={paths.serviceArea(org!, projectId!, se!, "observability", "edge-requests")}>Edge requests</NavLink></Button>
          </span>
        }>
          A static site is files served from the edge. It runs no process, so it has no {title.toLowerCase()}. Its builds are under Deployments and its traffic is in Observability.
        </EmptyState>
      </Card>
    </div>
  );
}
