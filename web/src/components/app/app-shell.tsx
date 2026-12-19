import { useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate, useParams, useRouterState, useSearch } from "@tanstack/react-router";
import { Activity, BarChart3, ChevronsUpDown, Ellipsis, FolderGit2, LayoutGrid, LogOut, PanelLeft, Rocket, ScrollText, Search } from "lucide-react";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { api } from "@/api/client";
import { useMe, useProjects } from "@/api/hooks";
import { Kbd } from "@/components/ui/kbd";
import { CommandMenu, type CommandEntry } from "@/components/ui/command";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { Wordmark } from "./logo";
import { ThemeToggle } from "./theme-toggle";

const initials = (s: string) => s.split(/[\s._-]+/).filter(Boolean).slice(0, 2).map((p) => p[0]!.toUpperCase()).join("");

function Avatar({ name, size = 20 }: { name: string; size?: number }) {
  return (
    <span aria-hidden style={{ width: size, height: size, fontSize: size * 0.45 }} className="inline-flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--ds-blue-700)] to-[var(--ds-purple-700)] font-semibold text-white">
      {initials(name)}
    </span>
  );
}

const navCls = "flex h-9 items-center gap-3 rounded-md px-2 tracking-[var(--tracking-ui)] text-muted hover:bg-hover hover:text-fg [&_svg]:size-4";
const navActive = "bg-active font-medium !text-fg";

function pageTitle(path: string, project?: string): string {
  if (/\/deployments\/[^/]+$/.test(path)) return "Deployment";
  if (path.endsWith("/deployments")) return "Deployments";
  if (path.endsWith("/logs")) return "Logs";
  if (path.endsWith("/metrics")) return "Metrics";
  if (project) return "Overview";
  return "Projects";
}

export function AppShell() {
  const { org, projectId } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const search = useSearch({ strict: false }) as { env?: string };
  const path = useRouterState({ select: (s) => s.location.pathname });
  const me = useMe().data;
  const projects = useProjects(org ?? "").data ?? [];
  const project = projects.find((p) => p.id === projectId);
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem("sidebar") === "collapsed");
  const [finding, setFinding] = useState(false);

  useEffect(() => localStorage.setItem("sidebar", collapsed ? "collapsed" : "open"), [collapsed]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      const typing = !!t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setFinding(true);
      } else if (!typing && !e.metaKey && !e.ctrlKey && !e.altKey && e.key.toLowerCase() === "f") {
        e.preventDefault();
        setFinding(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const entries = useMemo<CommandEntry[]>(() => {
    if (!org) return [];
    const list: CommandEntry[] = [{ id: "projects", title: "Projects", subtitle: org, icon: <LayoutGrid strokeWidth={1.5} />, run: () => void navigate({ to: "/$org", params: { org } }) }];
    for (const p of projects) {
      const params = { org, projectId: p.id };
      list.push({ id: `p-${p.id}`, title: p.full_name, subtitle: "Project", icon: <FolderGit2 strokeWidth={1.5} />, run: () => void navigate({ to: "/$org/p/$projectId", params }) });
      list.push({ id: `d-${p.id}`, title: "Deployments", subtitle: p.full_name, icon: <Rocket strokeWidth={1.5} />, run: () => void navigate({ to: "/$org/p/$projectId/deployments", params, search: {} }) });
      list.push({ id: `l-${p.id}`, title: "Logs", subtitle: p.full_name, icon: <ScrollText strokeWidth={1.5} />, run: () => void navigate({ to: "/$org/p/$projectId/logs", params, search: {} }) });
      list.push({ id: `m-${p.id}`, title: "Metrics", subtitle: p.full_name, icon: <BarChart3 strokeWidth={1.5} />, run: () => void navigate({ to: "/$org/p/$projectId/metrics", params, search: {} }) });
    }
    return list;
  }, [org, projects, navigate]);

  async function signOut() {
    try {
      await api("DELETE", "/api/v1/session");
    } finally {
      qc.clear();
      void navigate({ to: "/login", search: {} });
    }
  }

  const orgs = me?.orgs ?? [];
  const currentOrg = orgs.find((m) => m.org.slug === org)?.org;
  const name = me?.user.display_name ?? "";

  const sidebar = (
    <aside className="flex h-full w-[255px] shrink-0 flex-col bg-bg">
      <div className="flex h-14 items-center gap-2 px-3">
        <Menu>
          <MenuTrigger asChild>
            <button className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-md px-2 hover:bg-hover" aria-label="Switch organization">
              <Avatar name={currentOrg?.name ?? "?"} />
              <span className="truncate font-medium tracking-[var(--tracking-ui)]">{currentOrg?.name ?? "Organization"}</span>
              <ChevronsUpDown className="ml-auto size-4 shrink-0 text-muted" strokeWidth={1.5} />
            </button>
          </MenuTrigger>
          <MenuContent align="start" className="w-60">
            <MenuLabel>Organizations</MenuLabel>
            {orgs.map((m) => (
              <MenuItem key={m.org.id} onSelect={() => void navigate({ to: "/$org", params: { org: m.org.slug } })}>
                <span className="flex items-center gap-2">
                  <Avatar name={m.org.name} />
                  {m.org.name}
                </span>
                <span className="text-xs text-muted">{m.role}</span>
              </MenuItem>
            ))}
          </MenuContent>
        </Menu>
      </div>
      <div className="px-3 pb-3">
        <button onClick={() => setFinding(true)} className="flex h-9 w-full items-center gap-2 rounded-md bg-surface px-3 text-faint shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:text-muted">
          <Search className="size-4" strokeWidth={1.5} />
          <span>Find</span>
          <Kbd className="ml-auto">F</Kbd>
        </button>
      </div>
      <nav aria-label="Main" className="flex-1 space-y-0.5 overflow-auto px-3">
        {org && (
          <Link to="/$org" params={{ org }} activeOptions={{ exact: true }} className={navCls} activeProps={{ className: navActive }}>
            <LayoutGrid strokeWidth={1.5} /> Projects
          </Link>
        )}
        {org && projectId && (
          <>
            <div className="px-2 pb-1 pt-4 text-xs text-faint">{project?.full_name ?? "Project"}</div>
            <Link to="/$org/p/$projectId" params={{ org, projectId }} search={{ env: search.env }} activeOptions={{ exact: true }} className={navCls} activeProps={{ className: navActive }}>
              <Activity strokeWidth={1.5} /> Overview
            </Link>
            <Link to="/$org/p/$projectId/deployments" params={{ org, projectId }} search={{ env: search.env }} className={navCls} activeProps={{ className: navActive }}>
              <Rocket strokeWidth={1.5} /> Deployments
            </Link>
            <Link to="/$org/p/$projectId/logs" params={{ org, projectId }} search={{ env: search.env }} className={navCls} activeProps={{ className: navActive }}>
              <ScrollText strokeWidth={1.5} /> Logs
            </Link>
            <Link to="/$org/p/$projectId/metrics" params={{ org, projectId }} search={{ env: search.env }} className={navCls} activeProps={{ className: navActive }}>
              <BarChart3 strokeWidth={1.5} /> Metrics
            </Link>
          </>
        )}
      </nav>
      <div className="flex h-14 items-center gap-2 px-3">
        <Avatar name={name || "?"} size={24} />
        <span className="min-w-0 flex-1 truncate tracking-[var(--tracking-ui)]">{me?.user.username}</span>
        <Menu>
          <MenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label="Account menu">
              <Ellipsis strokeWidth={1.5} />
            </Button>
          </MenuTrigger>
          <MenuContent side="top" align="start" className="w-60">
            <MenuLabel>
              <span className="block font-medium text-fg">{me?.user.display_name}</span>
              {me?.user.email}
            </MenuLabel>
            <MenuSeparator />
            <MenuItem onSelect={() => void signOut()}>
              Sign out <LogOut strokeWidth={1.5} />
            </MenuItem>
          </MenuContent>
        </Menu>
      </div>
    </aside>
  );

  return (
    <div className="flex h-screen overflow-hidden">
      <div className={cn("hidden border-r border-line md:block", collapsed && "md:hidden")}>{sidebar}</div>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="relative flex h-14 shrink-0 items-center gap-3 border-b border-line px-4">
          <Button variant="ghost" size="icon" aria-label={collapsed ? "Show sidebar" : "Hide sidebar"} onClick={() => setCollapsed((c) => !c)} className="hidden md:inline-flex">
            <PanelLeft strokeWidth={1.5} />
          </Button>
          <span className="md:hidden"><Wordmark /></span>
          {org && (
            <>
              <span className="hidden h-5 w-px bg-line md:block" />
              <ProjectSwitcher org={org} current={project?.full_name} projectId={projectId} />
            </>
          )}
          <h2 className="pointer-events-none absolute inset-x-0 text-center font-medium tracking-[var(--tracking-ui)]">{pageTitle(path, projectId)}</h2>
          <div className="relative ml-auto flex items-center gap-1">
            <ThemeToggle />
          </div>
        </header>
        <main className="min-h-0 flex-1 overflow-auto">
          <Outlet />
        </main>
      </div>
      <CommandMenu open={finding} onOpenChange={setFinding} entries={entries} />
    </div>
  );
}

function ProjectSwitcher({ org, current, projectId }: { org: string; current?: string; projectId?: string }) {
  const projects = useProjects(org).data ?? [];
  const navigate = useNavigate();
  const label: ReactNode = current ?? "All projects";
  return (
    <Menu>
      <MenuTrigger asChild>
        <button className="relative z-10 flex h-8 items-center gap-2 rounded-md px-2 hover:bg-hover" aria-label="Switch project">
          <FolderGit2 className="size-4 text-muted" strokeWidth={1.5} />
          <span className="max-w-48 truncate font-medium tracking-[var(--tracking-ui)]">{label}</span>
          <ChevronsUpDown className="size-4 text-muted" strokeWidth={1.5} />
        </button>
      </MenuTrigger>
      <MenuContent align="start" className="w-64">
        <MenuLabel>Projects</MenuLabel>
        {projects.map((p) => (
          <MenuItem key={p.id} onSelect={() => void navigate({ to: "/$org/p/$projectId", params: { org, projectId: p.id } })} className={p.id === projectId ? "bg-hover" : undefined}>
            {p.full_name}
          </MenuItem>
        ))}
        <MenuSeparator />
        <MenuItem onSelect={() => void navigate({ to: "/$org", params: { org } })}>All projects</MenuItem>
      </MenuContent>
    </Menu>
  );
}
