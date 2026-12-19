import { Link, useParams } from "@tanstack/react-router";
import { FolderGit2, Search } from "lucide-react";
import { useState } from "react";
import { useDeployments, useProjects, useServiceEnvs } from "@/api/hooks";
import type { Project } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark } from "@/components/app/logo";
import { PageHeader } from "@/components/app/page-header";
import { StatusDot } from "@/components/app/status-dot";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { when } from "@/lib/format";
import { deploymentStatus } from "@/lib/status";

function ProjectCard({ org, project }: { org: string; project: Project }) {
  const envs = useServiceEnvs(org, project.id);
  const prod = envs.data?.find((e) => e.environment_name === "production") ?? envs.data?.[0];
  const deps = useDeployments(org, prod?.id);
  const latest = deps.data?.[0];
  return (
    <Link to="/$org/p/$projectId" params={{ org, projectId: project.id }} search={{}} className="block rounded-md outline-offset-2">
      <Card className="h-full p-4 transition-colors hover:bg-hover">
        <div className="flex items-center gap-3">
          <span className="flex size-10 items-center justify-center rounded-full bg-gradient-to-br from-[var(--ds-teal-700)] to-[var(--ds-blue-700)] font-semibold text-white">{project.full_name.split("/")[1]?.[0]?.toUpperCase()}</span>
          <div className="min-w-0">
            <div className="truncate font-semibold tracking-[var(--tracking-ui)]">{project.full_name.split("/")[1]}</div>
            <div className="flex items-center gap-1.5 text-muted"><GitHubMark className="size-3.5" />{project.full_name}</div>
          </div>
        </div>
        <div className="mt-4 flex items-center justify-between border-t border-line pt-3 text-muted">
          {envs.isLoading ? (
            <Skeleton className="h-5 w-32" />
          ) : latest ? (
            <>
              <StatusDot {...deploymentStatus(latest)} className="text-fg" />
              <span>{when(latest.created_at)}</span>
            </>
          ) : (
            <span>No deployments yet</span>
          )}
        </div>
        <div className="mt-2 text-xs text-faint">{envs.data ? `${new Set(envs.data.map((e) => e.service_name)).size} service${envs.data.length === 1 ? "" : "s"} · ${new Set(envs.data.map((e) => e.environment_name)).size} environment${new Set(envs.data.map((e) => e.environment_name)).size === 1 ? "" : "s"}` : " "}</div>
      </Card>
    </Link>
  );
}

export function ProjectsPage() {
  const { org } = useParams({ from: "/authed/$org/" });
  const q = useProjects(org);
  const [filter, setFilter] = useState("");
  const shown = (q.data ?? []).filter((p) => p.full_name.toLowerCase().includes(filter.toLowerCase()));

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Projects" description="Every GitHub repository connected to this organization." />
      <Input aria-label="Search projects" placeholder="Search projects…" left={<Search strokeWidth={1.5} />} value={filter} onChange={(e) => setFilter(e.target.value)} wrapperClassName="mb-4 max-w-md" />
      {q.isLoading ? (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-36" />)}</div>
      ) : q.isError ? (
        <Card><EmptyState icon={<FolderGit2 />} title="Couldn't load projects">{(q.error as Error).message}</EmptyState></Card>
      ) : shown.length === 0 ? (
        <Card><EmptyState icon={<FolderGit2 />} title={filter ? "No projects match" : "No projects yet"}>{filter ? "Try a different name." : "Install the GitHub App on a repository to import it as a project."}</EmptyState></Card>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{shown.map((p) => <ProjectCard key={p.id} org={org} project={p} />)}</div>
      )}
    </div>
  );
}
