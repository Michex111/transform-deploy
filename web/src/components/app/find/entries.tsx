import { projectName } from "@/lib/project";
import { BookOpen, Box, FileText, FolderGit2, History, LayoutGrid, Moon, PanelLeft, Plus, Settings, SlidersHorizontal, Sun, UserPlus, Users, KeyRound, type LucideIcon } from "lucide-react";
import type { Me, Project, Role, ServiceEnv } from "@/api/types";
import type { CommandEntry } from "@/components/ui/command";
import { paths } from "@/lib/paths";
import { atLeast } from "@/lib/roles";
import { hasPage } from "@/lib/service-type";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import { navFor, scopeOf, type Scope } from "../sidebar/nav";
import { PLATFORM_PANELS, panelRows } from "../sidebar/platform";
import { SETTINGS_CARDS } from "./settings-index";

export interface FindCtx {
  /** The team in the URL, or the person's default team on the account pages. */
  org?: string;
  projectId?: string;
  se?: string;
  path: string;
  role?: Role;
  me?: Me;
  projects: Project[];
  envs: ServiceEnv[];
  docs: { slug: string; title: string; href: string; group: string }[];
  recent: string[];
  dark: boolean;
  go: (href: string) => void;
  toggleTheme: () => void;
  toggleSidebar: () => void;
}

const icon = (I: LucideIcon) => <I strokeWidth={1.5} />;

/** Everything Find can jump to from where the person is. */
export function findEntries(c: FindCtx): CommandEntry[] {
  const pages: (CommandEntry & { href: string })[] = [];
  const seen = new Set<string>();
  const page = (href: string, title: string, subtitle: string, I: LucideIcon, extra: Partial<CommandEntry> = {}) => {
    // A settings card shares its page's address; a page is listed once.
    const key = extra.keywords === undefined && !extra.id ? href : `${href}#${title}`;
    if (seen.has(key)) return;
    seen.add(key);
    pages.push({ id: `page-${key}`, title, subtitle, href, group: "Pages", icon: icon(I), run: () => c.go(href), ...extra });
  };

  const org = c.org;
  const orgName = c.me?.orgs.find((m) => m.org.slug === org)?.org.name ?? org ?? "";
  const project = c.projects.find((p) => p.id === c.projectId);
  const env = c.envs.find((e) => e.id === c.se);
  const here = project ? projectName(project) : "Project";
  if (org) {
    const current: Scope = scopeOf({ org, projectId: c.projectId, se: c.se });
    const levels: { scope: Scope; where: string; ctx: { org: string; projectId?: string; se?: string } }[] = [{ scope: "org", where: orgName, ctx: { org } }];
    if (c.projectId) levels.push({ scope: "project", where: here, ctx: { org, projectId: c.projectId } });
    if (c.projectId && c.se) levels.push({ scope: "service", where: `${here} / ${env ? serviceEnvLabel(env) : "service"}`, ctx: { org, projectId: c.projectId, se: c.se } });
    // Where the person is comes first.
    levels.sort((a, b) => Number(b.scope === current) - Number(a.scope === current));
    for (const l of levels) for (const n of navFor(l.scope, c.role, env?.service_type)) page(n.href(l.ctx), n.label, l.where, n.icon, { searchOnly: l.scope !== current });

    for (const l of levels) {
      if (l.scope === "project") continue;
      for (const spec of Object.values(PLATFORM_PANELS)) {
        if (spec.base === "store" || (spec.base === "org" && l.scope !== "org") || (spec.base === "service" && l.scope !== "service")) continue;
        for (const r of panelRows(spec, l.ctx, env?.service_type)) if (r.kind === "page") page(r.href, r.label === "Overview" ? `${spec.title} Overview` : r.label, `${l.where} / ${spec.title}`, SlidersHorizontal, { searchOnly: true });
      }
    }

    const admin = atLeast(c.role, "admin");
    const settings = (where: string, links: [label: string, href: string][]) => {
      for (const [label, href] of links) page(href, `${label} settings`, `${where} / Settings`, Settings, { searchOnly: true });
    };
    settings(orgName, [["General", paths.orgSettings(org)], ["My Notifications", paths.teamSettings(org, "notifications")], ["Shared Variables", paths.sharedEnv(org)], ...(admin ? ([["Billing", paths.billing(org)], ["Spend Management", paths.teamSettings(org, "spend")], ["Invoices", paths.teamSettings(org, "invoices")], ["Webhooks", paths.teamSettings(org, "webhooks")], ["Deployment Protection", paths.teamSettings(org, "protection")], ["Git", paths.teamSettings(org, "git")], ["Security", paths.teamSettings(org, "security")], ["Log Drains", paths.teamSettings(org, "log-drains")]] as [string, string][]) : [])]);
    if (c.projectId) settings(here, [["General", paths.projectSettings(org, c.projectId)], ["Environments", paths.projectEnvironments(org, c.projectId)], ["Deploy hooks", paths.projectHooks(org, c.projectId)]]);
    if (c.projectId && c.se) {
      const s = (p: "" | "runtime" | "environment" | "advanced") => paths.serviceSettings(org, c.projectId!, c.se!, p);
      settings(`${here} / ${env?.service_name ?? "service"}`, [["General", s("")], ...(env?.service_type === "static" ? [] : [["Runtime", s("runtime")] as [string, string]]), ["Environment", s("environment")], ["Advanced", s("advanced")]]);
    }

    const card = (title: string, href: string, where: string, keywords = "") => page(href, title, `${where} / Settings`, Settings, { id: `card-${href}-${title}`, group: "Settings", keywords, searchOnly: true });
    for (const k of SETTINGS_CARDS.org) if (!k.admin || admin) card(k.title, k.page ? `/${org}/settings/${k.page}` : paths.orgSettings(org), orgName, k.keywords);
    if (c.projectId) for (const k of SETTINGS_CARDS.project) card(k.title, paths.projectSettings(org, c.projectId), here, k.keywords);
    if (c.projectId && c.se) for (const k of SETTINGS_CARDS.service) if (hasPage(env?.service_type, `settings/${k.page}`)) card(k.title, paths.serviceSettings(org, c.projectId, c.se, k.page as "" | "runtime" | "environment" | "advanced"), `${here} / ${env?.service_name ?? "service"}`, k.keywords);
  }

  const onAccount = c.path.startsWith("/account");
  for (const [title, href, I] of [["Account", paths.account(), Users], ["Account Settings", paths.account("settings"), Settings], ["Authentication", paths.account("authentication"), KeyRound], ["Tokens", paths.account("tokens"), KeyRound]] as const) page(href, title, "Account", I, { searchOnly: !onAccount });
  for (const k of SETTINGS_CARDS.account) page(paths.account("settings"), k.title, "Account / Settings", Settings, { id: `card-account-${k.title}`, group: "Settings", keywords: k.keywords ?? "", searchOnly: true });

  const projects: CommandEntry[] = [];
  if (org) {
    projects.push({ id: "projects", title: "All projects", subtitle: orgName, icon: icon(LayoutGrid), group: "Projects and services", run: () => c.go(paths.org(org)) });
    for (const p of c.projects) projects.push({ id: `p-${p.id}`, title: p.display_name || p.full_name, keywords: p.full_name, subtitle: "Project", icon: icon(FolderGit2), group: "Projects and services", run: () => c.go(paths.project(org, p.id)) });
    if (c.projectId) for (const e of c.envs) projects.push({ id: `s-${e.id}`, title: serviceEnvLabel(e), subtitle: `${here} / service`, icon: icon(Box), group: "Projects and services", run: () => c.go(paths.service(org, c.projectId!, e.id)) });
  }

  const teams: CommandEntry[] = (c.me?.orgs ?? []).map((m) => ({ id: `team-${m.org.slug}`, title: m.org.name, subtitle: "Team", icon: icon(Users), group: "Teams", run: () => c.go(paths.org(m.org.slug)) }));

  const act = (id: string, title: string, I: LucideIcon, run: () => void, keywords = ""): CommandEntry => ({ id: `act-${id}`, title, icon: icon(I), group: "Actions", keywords, run });
  const actions = [
    ...(org && atLeast(c.role, "admin") ? [act("import", "Import Project", Plus, () => c.go(paths.importProject(org)), "new repository github"), act("invite", "Invite Team Member", UserPlus, () => c.go(`${paths.members(org)}?invite=1`), "add member")] : []),
    act("token", "Create Access Token", KeyRound, () => c.go(paths.account("tokens")), "api cli"),
    act("theme", c.dark ? "Switch to light theme" : "Switch to dark theme", c.dark ? Sun : Moon, c.toggleTheme, "appearance mode"),
    act("sidebar", "Toggle sidebar", PanelLeft, c.toggleSidebar, "collapse hide"),
  ];

  const docs: CommandEntry[] = c.docs.map((d) => ({ id: `doc-${d.slug}`, title: d.title, subtitle: `Docs / ${d.group}`, icon: icon(d.slug ? FileText : BookOpen), group: "Docs", searchOnly: true, run: () => c.go(d.href) }));

  // Recently visited pages this list knows about, newest first, without the one being looked at.
  const recent: CommandEntry[] = c.recent.filter((href) => href !== c.path).flatMap((href) => {
    const hit = pages.find((p) => p.href === href && p.group === "Pages");
    return hit ? [{ ...hit, id: `recent-${href}`, group: "Recent", searchOnly: false, icon: icon(History) }] : [];
  }).slice(0, 4);
  // While browsing, a page under Recent is not listed again.
  const listed = new Set(recent.map((r) => r.id.slice("recent-".length)));

  return [...recent, ...pages.map((p) => (listed.has(p.href) && p.group === "Pages" ? { ...p, searchOnly: true } : p)), ...projects, ...teams, ...actions, ...docs];
}
