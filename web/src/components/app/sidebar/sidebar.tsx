import { useMatches, useParams, useRouterState } from "@tanstack/react-router";
import { ChevronLeft, ChevronRight, KeyRound, Settings, ShieldCheck, User } from "lucide-react";
import { Fragment, Suspense, useEffect, useState, type ComponentType } from "react";
import { useMe } from "@/api/hooks";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";
import { NavLink } from "../nav-link";
import { navFor, scopeOf, type NavItem, type PanelId } from "./nav";
import { useRole } from "@/lib/roles";
import { useServiceType } from "@/lib/service-type";
import { OrgSettingsPanel, ProjectSettingsPanel, ServiceSettingsPanel } from "./panels/links-panel";
import { PlatformPanel } from "./panels/platform-panel";
import { LogsPanel, TracesPanel } from "./panels/lazy";

interface PanelProps {
  onBack: () => void;
  /** Push a nested panel (a row with a chevron inside a panel). */
  onOpen: (p: PanelId) => void;
}
const platform = (id: PanelId) => (p: PanelProps) => <PlatformPanel id={id} {...p} />;
const PANELS: Record<PanelId, ComponentType<PanelProps>> = {
  logs: LogsPanel,
  traces: TracesPanel,
  "org-settings": OrgSettingsPanel,
  "project-settings": ProjectSettingsPanel,
  "service-settings": ServiceSettingsPanel,
  observability: platform("observability"),
  firewall: platform("firewall"),
  cdn: platform("cdn"),
  sandboxes: platform("sandboxes"),
  store: platform("store"),
};

const rowCls = "flex h-9 items-center gap-3 rounded-md px-2 tracking-[var(--tracking-ui)] hover:bg-hover data-[active]:bg-active data-[active]:font-medium [&_svg]:size-4 [&_svg]:text-muted";

/**
 * The navigation stack. The root list shows the pages of the current scope (org, project or service); a row with a chevron
 * owns a panel. On a page that has a panel the sidebar slides to it; Back slides to the root list without touching the URL
 * (the page stays highlighted, with its chevron); clicking the row slides back in; any navigation re-syncs to the new page.
 * A panel can open a nested panel; Back then pops one level instead of going to the root list.
 */
export function SidebarNav() {
  const params = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const type = useServiceType(params.org, params.projectId, params.se);
  const asked = useMatches({ select: (ms) => ms[ms.length - 1]?.staticData?.panel }) as PanelId | undefined;
  // The filters of a page a static site does not have would filter nothing: the list stays.
  const pagePanel = type === "static" && (asked === "logs" || asked === "traces") ? undefined : asked;
  const [trail, setTrail] = useState<PanelId[]>(pagePanel ? [pagePanel] : []); // the open panels, outermost first; empty = the root list
  const [shown, setShown] = useState<PanelId | undefined>(pagePanel); // keeps the panel rendered while it slides out
  const view = trail.length ? "panel" : "root";

  useEffect(() => {
    setTrail(pagePanel ? [pagePanel] : []);
    if (pagePanel) setShown(pagePanel);
  }, [pagePanel, pathname]);

  const org = params.org;
  const role = useRole(org);
  if (!org) return pathname.startsWith("/account") ? <AccountNav /> : null;
  const ctx = { org, projectId: params.projectId, se: params.se };
  const items = navFor(scopeOf(ctx), role, type);
  const Panel = shown ? PANELS[shown] : undefined;

  const open = (it: NavItem) => {
    if (it.panel) {
      setShown(it.panel);
      setTrail([it.panel]);
    }
  };
  const back = () => {
    const next = trail.slice(0, -1);
    setTrail(next);
    if (next.length) setShown(next[next.length - 1]);
  };
  const push = (p: PanelId) => {
    setShown(p);
    setTrail([...trail, p]);
  };

  return (
    <div className="relative min-h-0 flex-1 overflow-hidden">
      <div className="flex h-full w-[200%] transition-transform duration-200 ease-out motion-reduce:transition-none" style={{ transform: view === "root" ? "translateX(0)" : "translateX(-50%)" }}>
        <nav aria-label="Main" inert={view !== "root"} className="h-full w-1/2 overflow-auto px-3 py-3 [mask-image:linear-gradient(to_bottom,transparent,#000_10px,#000_calc(100%-10px),transparent)]">
          {items.map((it, i) => (
            <Fragment key={it.id}>
              {i > 0 && items[i - 1]!.group !== it.group && <div role="separator" className="mx-2 my-2 h-px bg-line" />}
              <NavLink href={it.href(ctx)} exact={it.exact} className={cn(rowCls)} onClick={() => open(it)}>
                <it.icon strokeWidth={1.5} />
                <span className="flex-1">{it.label}</span>
                {it.panel && <ChevronRight className="!size-4" strokeWidth={1.5} />}
              </NavLink>
            </Fragment>
          ))}
        </nav>
        <div aria-label="Panel" inert={view === "root"} className="h-full w-1/2 overflow-auto px-3 py-3">
          {Panel && <Suspense fallback={null}><Panel onBack={back} onOpen={push} /></Suspense>}
        </div>
      </div>
    </div>
  );
}

/** The sidebar of the account pages, which belong to no team: its own list, and a way back to a team. */
function AccountNav() {
  const me = useMe().data;
  const back = me?.orgs.find((m) => m.org.slug === me.default_org)?.org ?? me?.orgs[0]?.org;
  const rows = [
    { label: "Overview", icon: User, href: paths.account(), exact: true },
    { label: "Settings", icon: Settings, href: paths.account("settings") },
    { label: "Authentication", icon: ShieldCheck, href: paths.account("authentication") },
    { label: "Tokens", icon: KeyRound, href: paths.account("tokens") },
  ];
  return (
    <nav aria-label="Account" className="min-h-0 flex-1 overflow-auto px-3 py-3">
      {rows.map((r) => (
        <NavLink key={r.href} href={r.href} exact={r.exact} className={cn(rowCls)}><r.icon strokeWidth={1.5} /><span className="flex-1">{r.label}</span></NavLink>
      ))}
      {back && (
        <>
          <div role="separator" className="mx-2 my-2 h-px bg-line" />
          <NavLink href={paths.org(back.slug)} className={cn(rowCls)}><ChevronLeft strokeWidth={1.5} /><span className="flex-1">Back to {back.name}</span></NavLink>
        </>
      )}
    </nav>
  );
}
