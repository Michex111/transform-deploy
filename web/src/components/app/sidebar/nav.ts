import { Archive, Boxes, Braces, Cog, Cpu, Database, Eye, Gauge, Globe, HardDrive, History, LayoutDashboard, LayoutGrid, LineChart, ListTree, Network, Plug, Rocket, ScrollText, Settings, Shield, ShieldCheck, Terminal, Users, Zap, type LucideIcon } from "lucide-react";
import type { Role } from "@/api/types";
import { atLeast } from "@/lib/roles";
import { paths } from "@/lib/paths";
import type { ServiceType } from "@/lib/service-type";

/** A sidebar panel a page can drill into (a `‹` back button, a title, page-specific controls). */
export type PanelId = "logs" | "traces" | "org-settings" | "service-settings" | "project-settings" | "observability" | "firewall" | "cdn" | "sandboxes" | "store";

export type Scope = "org" | "project" | "service";
export interface NavCtx {
  org: string;
  projectId?: string;
  se?: string;
  /** The blob store being looked at (store pages only). */
  sid?: string;
}
export interface NavItem {
  id: string;
  label: string;
  icon: LucideIcon;
  scope: Scope;
  /** Items in different groups are separated by a divider. */
  group: number;
  /** When set the row shows a chevron and opens that panel. */
  panel?: PanelId;
  /** Hidden below this role (the API would refuse the page anyway). */
  minRole?: Role;
  exact?: boolean;
  /** Shown only for services of this type: a static site has no process, so no logs, shell, disk… */
  only?: ServiceType;
  href: (c: Required<Pick<NavCtx, "org">> & NavCtx) => string;
}

/**
 * The sidebar's root list. Each phase of the dashboard adds its pages here (one entry each); the sidebar shows the items
 * of the deepest scope in the URL: org, project, or service.
 */
export const NAV: NavItem[] = [
  { id: "projects", label: "Projects", icon: LayoutGrid, scope: "org", group: 0, href: (c) => paths.org(c.org), exact: true },
  { id: "activity", label: "Activity", icon: History, scope: "org", group: 0, href: (c) => paths.activity(c.org) },
  { id: "org-observability", label: "Observability", icon: Eye, scope: "org", group: 1, panel: "observability", href: (c) => paths.orgArea(c.org, "observability") },
  { id: "org-stores", label: "Storage", icon: Database, scope: "org", group: 1, href: (c) => paths.orgArea(c.org, "stores") },
  { id: "sandboxes", label: "Sandboxes", icon: Boxes, scope: "org", group: 1, panel: "sandboxes", href: (c) => paths.orgArea(c.org, "sandboxes") },
  { id: "drives", label: "Drives", icon: Archive, scope: "org", group: 1, href: (c) => paths.orgArea(c.org, "drives") },
  { id: "members", label: "Members", icon: Users, scope: "org", group: 2, href: (c) => paths.members(c.org) },
  { id: "usage", label: "Usage", icon: Gauge, scope: "org", group: 2, href: (c) => paths.usage(c.org) },
  { id: "audit", label: "Audit log", icon: ShieldCheck, scope: "org", group: 2, minRole: "admin", href: (c) => paths.audit(c.org) },
  { id: "org-settings", label: "Settings", icon: Settings, scope: "org", group: 3, panel: "org-settings", href: (c) => paths.orgSettings(c.org) },

  { id: "project", label: "Overview", icon: LayoutDashboard, scope: "project", group: 0, exact: true, href: (c) => paths.project(c.org, c.projectId!) },
  { id: "project-activity", label: "Activity", icon: History, scope: "project", group: 0, href: (c) => paths.projectActivity(c.org, c.projectId!) },
  { id: "project-stores", label: "Storage", icon: Database, scope: "project", group: 1, href: (c) => paths.projectArea(c.org, c.projectId!, "stores") },
  { id: "project-env", label: "Environment Variables", icon: Braces, scope: "project", group: 1, href: (c) => paths.projectEnv(c.org, c.projectId!) },
  { id: "daemons", label: "Daemons", icon: Cog, scope: "project", group: 1, href: (c) => paths.projectArea(c.org, c.projectId!, "daemons") },
  { id: "project-settings", label: "Settings", icon: Settings, scope: "project", group: 2, panel: "project-settings", href: (c) => paths.projectSettings(c.org, c.projectId!) },

  { id: "service", label: "Overview", icon: LayoutDashboard, scope: "service", group: 0, exact: true, href: (c) => paths.service(c.org, c.projectId!, c.se!) },
  { id: "deployments", label: "Deployments", icon: Rocket, scope: "service", group: 0, href: (c) => paths.deployments(c.org, c.projectId!, c.se!) },
  { id: "logs", only: "container", label: "Logs", icon: ScrollText, scope: "service", group: 1, panel: "logs", href: (c) => paths.logs(c.org, c.projectId!, c.se!) },
  { id: "traces", only: "container", label: "Traces", icon: ListTree, scope: "service", group: 1, panel: "traces", href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "traces") },
  { id: "analytics", label: "Analytics", icon: LineChart, scope: "service", group: 1, href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "analytics") },
  { id: "speed-insights", label: "Speed Insights", icon: Zap, scope: "service", group: 1, href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "speed-insights") },
  { id: "observability", label: "Observability", icon: Eye, scope: "service", group: 1, panel: "observability", href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "observability") },
  { id: "firewall", label: "Firewall", icon: Shield, scope: "service", group: 1, panel: "firewall", href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "firewall") },
  { id: "cdn", label: "CDN", icon: Network, scope: "service", group: 1, panel: "cdn", href: (c) => paths.serviceArea(c.org, c.projectId!, c.se!, "cdn") },
  { id: "compute", only: "container", label: "Compute", icon: Cpu, scope: "service", group: 2, href: (c) => paths.compute(c.org, c.projectId!, c.se!) },
  { id: "disk", only: "container", label: "Disk", icon: HardDrive, scope: "service", group: 2, href: (c) => paths.disk(c.org, c.projectId!, c.se!) },
  { id: "shell", only: "container", label: "Shell", icon: Terminal, scope: "service", group: 2, minRole: "developer", href: (c) => paths.shell(c.org, c.projectId!, c.se!) },
  { id: "connect", label: "Connect", icon: Plug, scope: "service", group: 2, href: (c) => paths.connect(c.org, c.projectId!, c.se!) },
  { id: "env", only: "container", label: "Environment Variables", icon: Braces, scope: "service", group: 3, href: (c) => paths.env(c.org, c.projectId!, c.se!) },
  { id: "domains", label: "Domains", icon: Globe, scope: "service", group: 3, href: (c) => paths.domains(c.org, c.projectId!, c.se!) },
  { id: "service-settings", label: "Settings", icon: Settings, scope: "service", group: 4, panel: "service-settings", href: (c) => paths.serviceSettings(c.org, c.projectId!, c.se!) },
];

export const scopeOf = (c: NavCtx): Scope => (c.se ? "service" : c.projectId ? "project" : "org");
/**
 * The items of a scope the role may see. (With no role yet, only the unrestricted ones.) For a service, `type` leaves out
 * what that type of service does not have; while it is unknown, only what every service has.
 */
export const navFor = (scope: Scope, role?: Role, type?: ServiceType) => NAV.filter((n) => n.scope === scope && (!n.minRole || atLeast(role, n.minRole)) && (!n.only || n.only === type));
