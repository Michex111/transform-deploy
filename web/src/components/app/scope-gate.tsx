import { Outlet, useParams } from "@tanstack/react-router";
import { useProject, useServiceEnvs } from "@/api/hooks";
import { LoadErrorCard } from "./load-error";

/**
 * The frame of a project's and of a service's pages. Every page under it needs these, so when they fail to load it says
 * so here, rather than each page sitting on a skeleton for good.
 */
export function ProjectGate() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const q = useProject(org, projectId);
  return q.isLoadingError ? <div className="mx-auto max-w-6xl p-6"><LoadErrorCard query={q} what="this project" /></div> : <Outlet />;
}

export function ServiceGate() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const q = useServiceEnvs(org, projectId);
  return q.isLoadingError ? <div className="mx-auto max-w-6xl p-6"><LoadErrorCard query={q} what="this service" /></div> : <Outlet />;
}
