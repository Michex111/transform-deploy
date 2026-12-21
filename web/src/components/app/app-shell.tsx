import { Outlet, useParams, useRouter, useRouterState } from "@tanstack/react-router";
import { Box, FolderGit2, LayoutGrid, Search } from "lucide-react";
import { Dialog } from "radix-ui";
import { useEffect, useMemo, useState } from "react";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import { CommandMenu, type CommandEntry } from "@/components/ui/command";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";
import { useRole } from "@/lib/roles";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import { UserRow } from "./account-menu";
import { EdgeToggle } from "./sidebar/edge-toggle";
import { OrgSwitcher } from "./org-switcher";
import { navFor, scopeOf } from "./sidebar/nav";
import { PromoCard } from "./sidebar/promo-card";
import { SidebarNav } from "./sidebar/sidebar";
import { TopBar } from "./top-bar";

/** Org switcher, Find, the navigation stack and the user row: the sidebar's contents, on the page and in the mobile drawer. */
function SidebarBody({ onFind }: { onFind: () => void }) {
  return (
    <>
      <div className="flex h-14 shrink-0 items-center px-3"><OrgSwitcher /></div>
      <div className="px-3 pb-1">
        <button onClick={onFind} className="flex h-9 w-full items-center gap-2 rounded-md bg-surface px-3 text-faint shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:text-muted">
          <Search className="size-4" strokeWidth={1.5} />
          <span>Find</span>
          <Kbd className="ml-auto hidden md:inline-flex">F</Kbd>
        </button>
      </div>
      <SidebarNav />
      <PromoCard />
      <UserRow />
    </>
  );
}

/** Below 768px the sidebar is a drawer from the left, opened from the top bar and closed by choosing a page. */
function MobileNav({ open, onOpenChange, onFind }: { open: boolean; onOpenChange: (o: boolean) => void; onFind: () => void }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  useEffect(() => onOpenChange(false), [pathname, onOpenChange]);
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50 md:hidden" />
        <Dialog.Content aria-label="Navigation" aria-describedby={undefined} className="td-sheet-left fixed inset-y-0 left-0 z-50 flex w-[min(300px,85vw)] flex-col border-r border-line bg-bg outline-none md:hidden">
          <Dialog.Title className="sr-only">Navigation</Dialog.Title>
          <SidebarBody onFind={onFind} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function AppShell() {
  const { org, projectId, se } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const router = useRouter();
  const projects = useProjects(org ?? "").data ?? [];
  const envs = useServiceEnvs(org ?? "", projectId ?? "").data ?? [];
  const role = useRole(org);
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem("sidebar") === "collapsed");
  const [finding, setFinding] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);

  useEffect(() => localStorage.setItem("sidebar", collapsed ? "collapsed" : "open"), [collapsed]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      const typing = !!t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setFinding(true);
      } else if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "b") {
        e.preventDefault();
        setCollapsed((c) => !c);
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
    if (projectId) for (const e of envs) list.push({ id: `s-${e.id}`, title: serviceEnvLabel(e), subtitle: "Service", icon: <Box strokeWidth={1.5} />, run: go(paths.service(org, projectId, e.id)) });
    return list;
  }, [org, projectId, se, projects, envs, router, role]);

  return (
    <div className="flex h-screen overflow-hidden">
      <a href="#main" className="sr-only z-[60] rounded-md bg-surface px-3 py-2 shadow-popover focus:not-sr-only focus:fixed focus:left-3 focus:top-3">Skip to content</a>
      {/* The wrapper's width animates; the sidebar inside keeps its width and slides out, so nothing reflows. */}
      <div className={cn("group/sidebar relative hidden shrink-0 transition-[width] duration-200 ease-out motion-reduce:transition-none md:block", collapsed ? "w-0" : "w-[255px]")}>
        <aside
          aria-label="Sidebar"
          inert={collapsed}
          aria-hidden={collapsed || undefined}
          className={cn("flex h-full w-[255px] flex-col overflow-hidden border-r border-line bg-bg transition-[opacity,transform] duration-200 ease-out motion-reduce:transition-none", collapsed && "-translate-x-2 opacity-0")}
        >
          <SidebarBody onFind={() => setFinding(true)} />
        </aside>
        {!collapsed && <EdgeToggle onClick={() => setCollapsed(true)} />}
      </div>
      <MobileNav open={mobileOpen} onOpenChange={setMobileOpen} onFind={() => { setMobileOpen(false); setFinding(true); }} />
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar collapsed={collapsed} onShow={() => setCollapsed(false)} onOpenMobile={() => setMobileOpen(true)} />
        <main id="main" tabIndex={-1} className="min-h-0 flex-1 overflow-auto outline-none">
          <Outlet />
        </main>
      </div>
      <CommandMenu open={finding} onOpenChange={setFinding} entries={entries} />
    </div>
  );
}
