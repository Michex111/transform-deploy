import { Outlet, useParams, useRouter } from "@tanstack/react-router";
import { Box, FolderGit2, LayoutGrid, Search } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import { CommandMenu, type CommandEntry } from "@/components/ui/command";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";
import { useRole } from "@/lib/roles";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import { UserRow } from "./account-menu";
import { OrgSwitcher } from "./org-switcher";
import { navFor, scopeOf } from "./sidebar/nav";
import { SidebarNav } from "./sidebar/sidebar";
import { TopBar } from "./top-bar";

export function AppShell() {
  const { org, projectId, se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const router = useRouter();
  const projects = useProjects(org ?? "").data ?? [];
  const envs = useServiceEnvs(org ?? "", projectId ?? "").data ?? [];
  const role = useRole(org);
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

  // Find lists the current scope's pages (from the nav registry), then projects and services to jump to.
  const entries = useMemo<CommandEntry[]>(() => {
    if (!org) return [];
    const go = (href: string) => () => router.history.push(href);
    const ctx = { org, projectId, se };
    const list: CommandEntry[] = navFor(scopeOf(ctx), role).map((n) => ({ id: `nav-${n.id}`, title: n.label, subtitle: "Page", icon: <n.icon strokeWidth={1.5} />, run: go(n.href(ctx)) }));
    list.push({ id: "projects", title: "Projects", subtitle: org, icon: <LayoutGrid strokeWidth={1.5} />, run: go(paths.org(org)) });
    for (const p of projects) list.push({ id: `p-${p.id}`, title: p.full_name, subtitle: "Project", icon: <FolderGit2 strokeWidth={1.5} />, run: go(paths.project(org, p.id)) });
    if (projectId) for (const e of envs) list.push({ id: `s-${e.id}`, title: serviceEnvLabel(e), subtitle: "Service", icon: <Box strokeWidth={1.5} />, run: go(paths.deployments(org, projectId, e.id)) });
    return list;
  }, [org, projectId, se, projects, envs, router, role]);

  return (
    <div className="flex h-screen overflow-hidden">
      <aside aria-label="Sidebar" className={cn("hidden w-[255px] shrink-0 flex-col border-r border-line bg-bg md:flex", collapsed && "md:hidden")}>
        <div className="flex h-14 shrink-0 items-center px-3"><OrgSwitcher /></div>
        <div className="px-3 pb-1">
          <button onClick={() => setFinding(true)} className="flex h-9 w-full items-center gap-2 rounded-md bg-surface px-3 text-faint shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:text-muted">
            <Search className="size-4" strokeWidth={1.5} />
            <span>Find</span>
            <Kbd className="ml-auto">F</Kbd>
          </button>
        </div>
        <SidebarNav />
        <UserRow />
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar collapsed={collapsed} onToggle={() => setCollapsed((c) => !c)} />
        <main className="min-h-0 flex-1 overflow-auto">
          <Outlet />
        </main>
      </div>
      <CommandMenu open={finding} onOpenChange={setFinding} entries={entries} />
    </div>
  );
}
