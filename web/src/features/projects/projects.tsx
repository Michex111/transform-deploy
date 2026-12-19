import { useParams, useRouter } from "@tanstack/react-router";
import { FolderGit2, LayoutGrid, List, Plus, Search } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useDeployments, useProjects, useServiceEnvs } from "@/api/hooks";
import { useDomains } from "@/api/org";
import type { Project } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark } from "@/components/app/logo";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Kbd } from "@/components/ui/kbd";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { deploymentStatus } from "@/lib/status";
import { ImportProjectSheet } from "./import-sheet";

type View = "grid" | "list";

/** What a project card or row shows: the production environment's latest deployment and its domain. */
function useProjectSummary(org: string, project: Project) {
  const envs = useServiceEnvs(org, project.id);
  const prod = envs.data?.find((e) => e.environment_name === "production") ?? envs.data?.[0];
  const latest = useDeployments(org, prod?.id).data?.[0];
  const domains = useDomains(org, prod?.id).data;
  const domain = domains?.find((d) => d.verified)?.hostname ?? domains?.[0]?.hostname;
  const services = envs.data ? new Set(envs.data.map((e) => e.service_name)).size : undefined;
  return { loading: envs.isLoading, latest, domain, services };
}

const Avatar = ({ project, size }: { project: Project; size: number }) => (
  <span aria-hidden style={{ width: size, height: size }} className="flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--ds-teal-700)] to-[var(--ds-blue-700)] font-semibold text-white">
    {project.full_name.split("/")[1]?.[0]?.toUpperCase()}
  </span>
);

function ProjectCard({ org, project }: { org: string; project: Project }) {
  const s = useProjectSummary(org, project);
  return (
    <NavLink href={paths.project(org, project.id)} className="block rounded-md outline-offset-2">
      <Card className="h-full p-4 transition-colors hover:bg-hover">
        <div className="flex items-center gap-3">
          <Avatar project={project} size={40} />
          <div className="min-w-0">
            <div className="truncate font-semibold tracking-[var(--tracking-ui)]">{project.full_name.split("/")[1]}</div>
            <div className="truncate text-muted">{s.domain ?? "No domain yet"}</div>
          </div>
        </div>
        <div className="mt-3 flex items-center gap-1.5 text-muted"><GitHubMark className="size-3.5" />{project.full_name}</div>
        <div className="mt-4 flex items-center justify-between border-t border-line pt-3 text-muted">
          {s.loading ? <Skeleton className="h-5 w-32" /> : s.latest ? (<><StatusDot {...deploymentStatus(s.latest)} className="text-fg" /><span>{when(s.latest.created_at)}</span></>) : <span>No deployments yet</span>}
        </div>
        <div className="mt-2 text-xs text-faint">{s.services === undefined ? " " : `${s.services} service${s.services === 1 ? "" : "s"}`}</div>
      </Card>
    </NavLink>
  );
}

function ProjectRow({ org, project }: { org: string; project: Project }) {
  const s = useProjectSummary(org, project);
  return (
    <NavLink href={paths.project(org, project.id)} className="flex h-14 items-center gap-4 border-b border-line px-4 last:border-0 hover:bg-hover/50">
      <Avatar project={project} size={28} />
      <span className="w-48 shrink-0 truncate font-medium">{project.full_name.split("/")[1]}</span>
      <span className="hidden min-w-0 flex-1 truncate text-muted md:block">{s.domain ?? "No domain yet"}</span>
      <span className="hidden w-56 shrink-0 items-center gap-1.5 truncate text-muted lg:flex"><GitHubMark className="size-3.5" />{project.full_name}</span>
      <span className="ml-auto flex w-40 shrink-0 items-center justify-end gap-3 text-muted">
        {s.latest && <StatusDot {...deploymentStatus(s.latest)} className="text-fg" />}
        <span>{s.latest ? when(s.latest.created_at) : ""}</span>
      </span>
    </NavLink>
  );
}

/** The org's projects. `importing` shows the import sheet over the list (the /$org/new route). */
export function ProjectsPage({ importing }: { importing?: boolean }) {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const router = useRouter();
  const role = useRole(org);
  const canImport = atLeast(role, "admin");
  const q = useProjects(org);
  const [filter, setFilter] = useState("");
  const [view, setView] = useState<View>(() => (localStorage.getItem("projects-view") === "list" ? "list" : "grid"));
  const search = useRef<HTMLInputElement>(null);
  const shown = (q.data ?? []).filter((p) => p.full_name.toLowerCase().includes(filter.toLowerCase()));

  useEffect(() => localStorage.setItem("projects-view", view), [view]);
  // `/` focuses the search field, as on the logs page.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (e.key === "/" && !e.metaKey && !e.ctrlKey && !(t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable))) {
        e.preventDefault();
        search.current?.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const importButton = canImport ? <Button onClick={() => router.history.push(paths.importProject(org))}><Plus strokeWidth={1.5} /> Import Project</Button> : undefined;

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Projects" description="Every GitHub repository connected to this organization." actions={importButton} />
      <div className="mb-4 flex items-center gap-2">
        <Input ref={search} aria-label="Search projects" placeholder="Search projects…" left={<Search strokeWidth={1.5} />} right={<Kbd>/</Kbd>} value={filter} onChange={(e) => setFilter(e.target.value)} wrapperClassName="max-w-md flex-1" />
        <Segmented label="View" iconOnly value={view} onChange={setView} options={[{ value: "grid", label: "Grid view", icon: <LayoutGrid strokeWidth={1.5} /> }, { value: "list", label: "List view", icon: <List strokeWidth={1.5} /> }]} />
      </div>
      {q.isLoading ? (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-36" />)}</div>
      ) : q.isError ? (
        <Card><EmptyState icon={<FolderGit2 />} title="Couldn't load projects">{(q.error as Error).message}</EmptyState></Card>
      ) : shown.length === 0 ? (
        <Card><EmptyState icon={<FolderGit2 />} title={filter ? "No projects match" : "No projects yet"} action={!filter ? importButton : undefined}>{filter ? "Try a different name." : "Import a GitHub repository to deploy it."}</EmptyState></Card>
      ) : view === "grid" ? (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{shown.map((p) => <ProjectCard key={p.id} org={org} project={p} />)}</div>
      ) : (
        <Card className="overflow-hidden">{shown.map((p) => <ProjectRow key={p.id} org={org} project={p} />)}</Card>
      )}
      {importing && <ImportProjectSheet org={org} onClose={() => router.history.push(paths.org(org))} />}
    </div>
  );
}
