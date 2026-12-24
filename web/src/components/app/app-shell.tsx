import { Outlet, useParams, useRouterState } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { Dialog } from "radix-ui";
import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";
import { useLiveData } from "@/lib/live";
import { UserRow } from "./account-menu";
import { rememberPage } from "./find/recent";
import { EdgeToggle } from "./sidebar/edge-toggle";
import { OrgSwitcher } from "./org-switcher";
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

const Find = lazy(() => import("./find/find"));

export function AppShell() {
  const { org } = useParams({ strict: false }) as { org?: string };
  useLiveData(org);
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
      } else if (!typing && !e.metaKey && !e.ctrlKey && !e.altKey && e.key.toLowerCase() === "f" && !document.querySelector('[role="dialog"]')) {
        e.preventDefault();
        setFinding(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const toggleSidebar = useCallback(() => setCollapsed((c) => !c), []);
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  useEffect(() => rememberPage(pathname), [pathname]);
  // Once opened it stays mounted, so closing can animate.
  const [found, setFound] = useState(false);
  if (finding && !found) setFound(true);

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
      {found && <Suspense fallback={null}><Find open={finding} onOpenChange={setFinding} toggleSidebar={toggleSidebar} /></Suspense>}
    </div>
  );
}
