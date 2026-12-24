import { projectName } from "@/lib/project";
import { useParams, useRouter } from "@tanstack/react-router";
import { Ellipsis, ExternalLink, FolderGit2, LayoutGrid, List, Plus, Rocket, Search, Settings, Star } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useProjects } from "@/api/hooks";
import type { Project } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { LoadError } from "@/components/app/load-error";
import { Branch } from "@/components/app/commit-ref";
import { GitHubMark } from "@/components/app/logo";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Kbd } from "@/components/ui/kbd";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { deploymentStatus } from "@/lib/status";
import { ChecklistRing } from "./checklist";
import { HomePanels } from "./home-panels";
import { useProjectSummaries, type ProjectSummary } from "./use-summaries";

type View = "grid" | "list";
type Sort = "activity" | "name";

const name = (p: Project) => projectName(p);

/** Starred projects of a team, kept in this browser. */
function useFavorites(org: string) {
  const key = `favorites:${org}`;
  const load = (): string[] => {
    try {
      const v = JSON.parse(localStorage.getItem(key) ?? "[]") as unknown;
      return Array.isArray(v) ? (v as string[]) : [];
    } catch {
      return [];
    }
  };
  const [ids, setIds] = useState(load);
  useEffect(() => setIds(load()), [org]); // eslint-disable-line react-hooks/exhaustive-deps
  const toggle = (id: string) =>
    setIds((cur) => {
      const next = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
      localStorage.setItem(key, JSON.stringify(next));
      return next;
    });
  return { has: (id: string) => ids.includes(id), toggle };
}

const Avatar = ({ project, size }: { project: Project; size: number }) => (
  <span aria-hidden style={{ width: size, height: size }} className="flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--ds-teal-700)] to-[var(--ds-blue-700)] font-semibold text-white">
    {name(project)[0]?.toUpperCase()}
  </span>
);

interface ItemProps {
  org: string;
  s: ProjectSummary;
  favorite: boolean;
  onFavorite: () => void;
}

function ProjectMenu({ org, s, favorite, onFavorite }: ItemProps) {
  const p = s.project;
  return (
    <Menu>
      <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${name(p)}`} className="relative"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
      <MenuContent>
        <MenuItem onSelect={onFavorite}>{favorite ? "Remove from favorites" : "Add to favorites"} <Star strokeWidth={1.5} /></MenuItem>
        <MenuSeparator />
        {s.prod && <MenuItem asChild><NavLink href={paths.deployments(org, p.id, s.prod.id)}>Deployments <Rocket strokeWidth={1.5} /></NavLink></MenuItem>}
        <MenuItem asChild><NavLink href={paths.projectSettings(org, p.id)}>Settings <Settings strokeWidth={1.5} /></NavLink></MenuItem>
        {s.domain && <MenuItem asChild><a href={`https://${s.domain}`} target="_blank" rel="noreferrer">Visit <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
        <MenuItem asChild><a href={`https://github.com/${p.full_name}`} target="_blank" rel="noreferrer">View on GitHub <ExternalLink strokeWidth={1.5} /></a></MenuItem>
      </MenuContent>
    </Menu>
  );
}

/** The whole card opens the project; the ring and the menu sit above that link. */
function ProjectCard(props: ItemProps) {
  const { org, s, favorite } = props;
  const p = s.project;
  return (
    <Card className="relative h-full p-4 transition-colors hover:bg-hover">
      <NavLink href={paths.project(org, p.id)} aria-label={name(p)} className="absolute inset-0 rounded-md" />
      <div className="flex items-center gap-3">
        <Avatar project={p} size={32} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="truncate font-semibold tracking-[var(--tracking-ui)]">{name(p)}</span>
            {favorite && <Star className="size-3.5 shrink-0 fill-amber text-amber" aria-label="Favorite" />}
          </div>
          <div className="truncate text-muted">{s.domain ?? (s.domainLoading ? <Skeleton className="mt-0.5 h-4 w-32" /> : "No domain yet")}</div>
        </div>
        <ChecklistRing org={org} s={s} />
        <ProjectMenu {...props} />
      </div>
      <div className="mt-4 min-h-[44px]">
        {s.loading ? (
          <Skeleton className="h-5 w-40" />
        ) : s.latest ? (
          <>
            <div className="truncate">{s.message ?? s.latest.sha.slice(0, 7)}</div>
            <div className="flex items-center gap-2 text-muted"><StatusDot {...deploymentStatus(s.latest)} /><span>{when(s.latest.created_at)} on</span><Branch name={p.default_branch} /></div>
          </>
        ) : (
          <span className="text-muted">No deployments yet</span>
        )}
      </div>
      <div className="mt-3 flex items-center gap-1.5 border-t border-line pt-3 text-muted">
        <GitHubMark className="size-3.5" />
        <span className="min-w-0 flex-1 truncate">{p.full_name}</span>
        <span className="shrink-0 text-xs text-faint">{s.services === undefined ? "" : `${s.services} service${s.services === 1 ? "" : "s"}`}</span>
      </div>
    </Card>
  );
}

function ProjectRow(props: ItemProps) {
  const { org, s, favorite } = props;
  const p = s.project;
  return (
    <div className="relative flex h-14 items-center gap-4 border-b border-line px-4 last:border-0 hover:bg-hover/50">
      <NavLink href={paths.project(org, p.id)} aria-label={name(p)} className="absolute inset-0" />
      <Avatar project={p} size={28} />
      <span className="flex w-40 min-w-0 shrink-0 items-center gap-1.5 font-medium"><span className="truncate">{name(p)}</span>{favorite && <Star className="size-3.5 shrink-0 fill-amber text-amber" aria-label="Favorite" />}</span>
      <span className="hidden min-w-0 flex-1 truncate text-muted xl:block">{s.domain ?? (s.domainLoading ? "" : "No domain yet")}</span>
      <span className="hidden min-w-0 flex-1 truncate text-muted md:block">{s.message ?? ""}</span>
      <span className="ml-auto flex shrink-0 items-center justify-end gap-3 text-muted">
        {s.latest && <StatusDot {...deploymentStatus(s.latest)} className="text-fg" />}
        <span className="hidden sm:inline">{s.latest ? when(s.latest.created_at) : ""}</span>
      </span>
      <ProjectMenu {...props} />
    </div>
  );
}

/** The team home: what the team is using and being told on the left, its projects on the right. */
export function ProjectsPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const router = useRouter();
  const canImport = atLeast(useRole(org), "admin");
  const q = useProjects(org);
  const summaries = useProjectSummaries(org, q.data ?? []);
  const favorites = useFavorites(org);
  const [filter, setFilter] = useState("");
  const [sort, setSort] = useState<Sort>(() => (localStorage.getItem("projects-sort") === "name" ? "name" : "activity"));
  const [view, setView] = useState<View>(() => (localStorage.getItem("projects-view") === "list" ? "list" : "grid"));
  const search = useRef<HTMLInputElement>(null);
  const shown = summaries
    .filter((s) => `${name(s.project)} ${s.project.full_name}`.toLowerCase().includes(filter.toLowerCase()))
    .sort((a, b) => Number(favorites.has(b.project.id)) - Number(favorites.has(a.project.id)) || (sort === "name" ? name(a.project).localeCompare(name(b.project)) : b.activity.localeCompare(a.activity)));

  useEffect(() => localStorage.setItem("projects-view", view), [view]);
  useEffect(() => localStorage.setItem("projects-sort", sort), [sort]);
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

  const importButton = canImport ? <Button variant="primary" onClick={() => router.history.push(paths.importProject(org))}><Plus strokeWidth={1.5} /> Import Project</Button> : undefined;
  const item = (s: ProjectSummary) => ({ org, s, favorite: favorites.has(s.project.id), onFavorite: () => favorites.toggle(s.project.id) });

  return (
    <div className="mx-auto max-w-7xl p-6">
      <PageHeader title="Projects" description="Every GitHub repository connected to this organization." actions={importButton} />
      <div className="grid gap-6 lg:grid-cols-[300px_minmax(0,1fr)]">
        <div className="order-first lg:order-last">
          <div className="mb-4 flex flex-wrap items-center gap-2">
            <Input ref={search} aria-label="Search projects" placeholder="Search projects…" left={<Search strokeWidth={1.5} />} right={<Kbd>/</Kbd>} value={filter} onChange={(e) => setFilter(e.target.value)} wrapperClassName="min-w-48 flex-1" />
            <Select label="Sort by" value={sort} onChange={setSort} options={[{ value: "activity", label: "Recent activity" }, { value: "name", label: "Name" }]} />
            <Segmented label="View" iconOnly value={view} onChange={setView} options={[{ value: "grid", label: "Grid view", icon: <LayoutGrid strokeWidth={1.5} /> }, { value: "list", label: "List view", icon: <List strokeWidth={1.5} /> }]} />
          </div>
          {q.isLoading ? (
            <div className="grid gap-3 md:grid-cols-2">{[0, 1].map((i) => <Skeleton key={i} className="h-40" />)}</div>
          ) : q.isLoadingError ? (
            <Card><LoadError query={q} what="projects" /></Card>
          ) : shown.length === 0 ? (
            <Card><EmptyState icon={<FolderGit2 />} title={filter ? "No projects match" : "No projects yet"} action={!filter ? importButton : undefined}>{filter ? "Try a different name." : "Import a GitHub repository to deploy it."}</EmptyState></Card>
          ) : view === "grid" ? (
            <ul aria-label="Projects" className="grid gap-3 md:grid-cols-2">{shown.map((s) => <li key={s.project.id}><ProjectCard {...item(s)} /></li>)}</ul>
          ) : (
            <Card className="overflow-hidden"><ul aria-label="Projects">{shown.map((s) => <li key={s.project.id}><ProjectRow {...item(s)} /></li>)}</ul></Card>
          )}
        </div>
        <HomePanels org={org} summaries={summaries} className="space-y-6" />
      </div>
    </div>
  );
}
