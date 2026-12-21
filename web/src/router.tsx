import type { QueryClient } from "@tanstack/react-query";
import type { ComponentType, ReactElement } from "react";
import { createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent, Outlet, redirect, type AnyRoute, type RouterHistory } from "@tanstack/react-router";
import { ApiError } from "@/api/client";
import { meQuery } from "@/api/hooks";
import { AppShell } from "@/components/app/app-shell";
import { ErrorPage, NotFoundPage } from "@/features/platform/error-pages";
import { AccountAuthenticationPage, AccountOverviewPage, AccountSettingsPage, AccountTokensPage } from "@/features/account/account";
import { BillingPage } from "@/features/billing/billing";
import { InvoicesPage, SpendPage } from "@/features/billing/spend-invoices";
import { GitPage, NotificationsPage, ProtectionPage } from "@/features/team/protection-git-notifications";
import { WebhooksPage } from "@/features/team/webhooks";
import type { PanelId } from "@/components/app/sidebar/nav";
import { PLATFORM_PANELS, type PanelSpec } from "@/components/app/sidebar/platform";
import { PlaceholderPage } from "@/features/platform/placeholder";
import { LoginPage, SignupPage } from "@/features/auth/auth";
import { MarketingLayout } from "@/features/marketing/layout";
import { ActivityPage } from "@/features/activity/activity";
import { AuditPage } from "@/features/org/audit";
import { MembersPage } from "@/features/org/members";
import { OrgSettingsPage } from "@/features/org/settings";
import { UsagePage } from "@/features/org/usage";
import { ServiceAdvancedPage, ServiceEnvironmentPage, ServiceGeneralPage, ServiceRuntimePage } from "@/features/service-settings/pages";
import { ConnectPage } from "@/features/connect/connect";
import { DomainsPage } from "@/features/domains/domains";
import { EnvPage } from "@/features/env/env";
import { ComputePage } from "@/features/compute/compute";
import { DiskPage } from "@/features/disk/disk";
import { ShellPage } from "@/features/shell/shell";
import { DeploymentDetailPage } from "@/features/deployments/deployment-detail";
import { DeploymentLayout } from "@/features/deployments/deployment-layout";
import { DeploymentInstancesPage } from "@/features/deployments/instances-tab";
import { DeploymentSourcePage } from "@/features/deployments/source-tab";
import { DeploymentsPage } from "@/features/deployments/deployments";
import { DesignPage } from "@/features/design/design";
import type { LogSearch } from "@/lib/logfilters";
import type { MetricsSearch } from "@/lib/metrics";
import { RuntimeLogsPage } from "@/features/logs/runtime-logs";
import { MetricsChartPage } from "@/features/metrics/chart-page";
import { NotebookPage } from "@/features/observability/notebooks";
import { AnalyticsPage } from "@/features/analytics/analytics";
import { CDN_PAGES, CDN_SUBPAGES } from "@/features/cdn/pages";
import { DaemonsPage } from "@/features/drives/daemons";
import { DrivesPage } from "@/features/drives/drives";
import { SandboxDetail } from "@/features/sandboxes/detail";
import { SandboxesOverview } from "@/features/sandboxes/overview";
import { SandboxSnapshots } from "@/features/sandboxes/snapshots";
import { SpeedInsightsPage } from "@/features/insights/insights";
import { StoreKeys } from "@/features/storage/keys";
import { StoreBlobs, StoreProjects, StoreSettings, StoreStart } from "@/features/storage/store";
import { StoresPage } from "@/features/storage/stores-page";
import { FIREWALL_PAGES } from "@/features/firewall/pages";
import { OBSERVABILITY_PAGES } from "@/features/observability/pages";
import { TracesPage } from "@/features/traces/traces";
import { RouteDetailPage } from "@/features/observability/resources";

import { OverviewPage } from "@/features/project/overview";
import { ServiceOverviewPage } from "@/features/service/overview";
import { ProjectGeneralPage } from "@/features/project/settings-general";
import { ProjectEnvironmentsPage } from "@/features/project/settings-environments";
import { ProjectHooksPage } from "@/features/project/settings-hooks";
import { ProjectsPage } from "@/features/projects/projects";

const str = (v: unknown) => (typeof v === "string" && v ? v : undefined);
const authSearch = (s: Record<string, unknown>): { return_to?: string; github_error?: string } => {
  const r = str(s.return_to);
  const g = str(s.github_error);
  return { ...(r?.startsWith("/") && { return_to: r }), ...(g && /^[a-z_]{1,32}$/.test(g) && { github_error: g }) };
};
const logsSearch = (s: Record<string, unknown>): LogSearch => {
  const out: LogSearch = {};
  for (const k of ["q", "level", "stream", "instance", "deployment", "range", "since", "until"] as const) if (str(s[k])) out[k] = str(s[k]);
  return out;
};

const activitySearch = (s: Record<string, unknown>): { group?: string } => (str(s.group) ? { group: str(s.group) } : {});
const membersSearch = (s: Record<string, unknown>): { invite?: string } => (str(s.invite) ? { invite: str(s.invite) } : {});

const deploymentsSearch = (s: Record<string, unknown>): { status?: string; trigger?: string; q?: string } => ({
  ...(str(s.status) && { status: str(s.status) }),
  ...(str(s.trigger) && { trigger: str(s.trigger) }),
  ...(str(s.q) && { q: str(s.q) }),
});

const root = createRootRouteWithContext<{ qc: QueryClient }>()({
  component: Outlet,
  notFoundComponent: () => <div className="min-h-screen"><NotFoundPage /></div>,
});

const login = createRoute({ getParentRoute: () => root, path: "/login", validateSearch: authSearch, component: LoginPage });
const signup = createRoute({ getParentRoute: () => root, path: "/signup", validateSearch: authSearch, component: SignupPage });
const design = createRoute({ getParentRoute: () => root, path: "/design", component: DesignPage });

// Everything below needs a signed-in user; a 401 sends them to /login and back afterwards.
const authed = createRoute({
  getParentRoute: () => root,
  id: "authed",
  component: AppShell,
  notFoundComponent: NotFoundPage,
  beforeLoad: async ({ context, location }) => {
    try {
      await context.qc.ensureQueryData(meQuery);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) throw redirect({ to: "/login", search: { return_to: location.href } });
      throw e;
    }
  },
});

// The public site: home, pricing, changelog, help and the docs. They share one layout (header, footer, no sidebar), load on
// demand, and are open to everyone. A signed-in visitor to `/` goes straight to their dashboard; `/home` always shows the page.
// An organization may not be called any of these (reserved slugs, see openapi.yaml).
const marketing = createRoute({ getParentRoute: () => root, id: "marketing", component: MarketingLayout });
const landing = createRoute({
  getParentRoute: () => marketing,
  path: "/",
  validateSearch: (s: Record<string, unknown>): { github_error?: string } => ({ ...(authSearch(s).github_error && { github_error: authSearch(s).github_error }) }),
  beforeLoad: async ({ context, search }) => {
    try {
      const me = await context.qc.ensureQueryData(meQuery);
      const first = me.orgs.find((m) => m.org.slug === me.default_org)?.org.slug ?? me.orgs[0]?.org.slug;
      if (first) throw redirect({ to: "/$org", params: { org: first } });
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        // The control plane sends a failed GitHub sign-in back here with ?github_error=<code>; show it on the sign-in page.
        if (search.github_error) throw redirect({ to: "/login", search: { github_error: search.github_error } });
        return; // signed out: show the home page
      }
      throw e;
    }
  },
  component: lazyRouteComponent(() => import("@/features/marketing/home"), "HomePage"),
});
const homePage = createRoute({ getParentRoute: () => marketing, path: "/home", component: lazyRouteComponent(() => import("@/features/marketing/home"), "HomePage") });
const pricingPage = createRoute({ getParentRoute: () => marketing, path: "/pricing", component: lazyRouteComponent(() => import("@/features/marketing/pricing"), "PricingPage") });
const changelogPage = createRoute({ getParentRoute: () => marketing, path: "/changelog", component: lazyRouteComponent(() => import("@/features/marketing/changelog"), "ChangelogPage") });
const helpPage = createRoute({ getParentRoute: () => marketing, path: "/help", component: lazyRouteComponent(() => import("@/features/marketing/help"), "HelpPage") });
const docsRoot = createRoute({ getParentRoute: () => marketing, path: "/docs", component: lazyRouteComponent(() => import("@/features/docs/docs"), "DocsLayout") });
const docsIndex = createRoute({ getParentRoute: () => docsRoot, path: "/", component: lazyRouteComponent(() => import("@/features/docs/docs"), "DocsIndex") });
const docsPage = createRoute({ getParentRoute: () => docsRoot, path: "$", component: lazyRouteComponent(() => import("@/features/docs/docs"), "DocPageView") });

// The signed-in person's own pages, outside any team.
const accountRoot = createRoute({ getParentRoute: () => authed, path: "account", component: Outlet });
const accountPages = ([["/", "Account", AccountOverviewPage], ["settings", "Account Settings", AccountSettingsPage], ["authentication", "Authentication", AccountAuthenticationPage], ["tokens", "Tokens", AccountTokensPage]] as const).map(([path, title, component]) =>
  createRoute({ getParentRoute: () => accountRoot, path, staticData: { title }, component: component as () => ReactElement }),
);

// URL tree: /$org → /p/$projectId → /s/$se (a service in an environment) → its pages. See DESIGN.md.
const org = createRoute({ getParentRoute: () => authed, path: "$org", component: Outlet });
const projects = createRoute({ getParentRoute: () => org, path: "/", staticData: { title: "Projects" }, component: ProjectsPage });
const importProject = createRoute({ getParentRoute: () => org, path: "new", staticData: { title: "Projects" }, component: () => <ProjectsPage importing /> });
const activity = createRoute({ getParentRoute: () => org, path: "activity", validateSearch: activitySearch, staticData: { title: "Activity" }, component: ActivityPage });
const members = createRoute({ getParentRoute: () => org, path: "members", validateSearch: membersSearch, staticData: { title: "Members" }, component: MembersPage });
const usage = createRoute({ getParentRoute: () => org, path: "usage", staticData: { title: "Usage" }, component: UsagePage });
const audit = createRoute({ getParentRoute: () => org, path: "audit", staticData: { title: "Audit log" }, component: AuditPage });
const orgSettings = createRoute({ getParentRoute: () => org, path: "settings", staticData: { title: "Organization Settings", panel: "org-settings" }, component: OrgSettingsPage });
const teamSettings = ([["billing", "Billing", BillingPage], ["spend", "Spend Management", SpendPage], ["invoices", "Invoices", InvoicesPage], ["webhooks", "Webhooks", WebhooksPage], ["protection", "Deployment Protection", ProtectionPage], ["git", "Git", GitPage], ["notifications", "My Notifications", NotificationsPage]] as const).map(([path, title, component]) =>
  createRoute({ getParentRoute: () => org, path: `settings/${path}`, validateSearch: (s: Record<string, unknown>) => ({ ...(typeof s.checkout === "string" && { checkout: s.checkout }), ...(s.portal !== undefined && { portal: String(s.portal) }) }), staticData: { title, panel: "org-settings" }, component: component as () => ReactElement }),
);
const project = createRoute({ getParentRoute: () => org, path: "p/$projectId", component: Outlet });
const overview = createRoute({ getParentRoute: () => project, path: "/", staticData: { title: "Overview" }, component: OverviewPage });
const projectActivity = createRoute({ getParentRoute: () => project, path: "activity", validateSearch: activitySearch, staticData: { title: "Activity" }, component: ActivityPage });
const projectSettings = createRoute({ getParentRoute: () => project, path: "settings", component: Outlet });
const settingsPanel = { title: "Project Settings", panel: "project-settings" } as const;
const settingsGeneral = createRoute({ getParentRoute: () => projectSettings, path: "/", staticData: settingsPanel, component: ProjectGeneralPage });
const settingsEnvironments = createRoute({ getParentRoute: () => projectSettings, path: "environments", staticData: settingsPanel, component: ProjectEnvironmentsPage });
const settingsHooks = createRoute({ getParentRoute: () => projectSettings, path: "hooks", staticData: settingsPanel, component: ProjectHooksPage });
const service = createRoute({ getParentRoute: () => project, path: "s/$se", component: Outlet });
const serviceHome = createRoute({ getParentRoute: () => service, path: "/", staticData: { title: "Overview" }, component: ServiceOverviewPage });
const deployments = createRoute({ getParentRoute: () => service, path: "deployments", component: Outlet });
const deploymentList = createRoute({ getParentRoute: () => deployments, path: "/", validateSearch: deploymentsSearch, staticData: { title: "Deployments" }, component: DeploymentsPage });
const deployment = createRoute({ getParentRoute: () => deployments, path: "$deploymentId", staticData: { title: "Deployment", crumb: "deployment" }, component: DeploymentLayout });
const deploymentHome = createRoute({ getParentRoute: () => deployment, path: "/", staticData: { title: "Deployment", crumb: "deployment" }, component: DeploymentDetailPage });
const deploymentLogs = createRoute({ getParentRoute: () => deployment, path: "logs", validateSearch: logsSearch, staticData: { title: "Logs", panel: "logs", crumb: "deployment" }, component: RuntimeLogsPage });
const deploymentInstances = createRoute({ getParentRoute: () => deployment, path: "instances", staticData: { title: "Instances", crumb: "deployment" }, component: DeploymentInstancesPage });
const deploymentSource = createRoute({ getParentRoute: () => deployment, path: "source", staticData: { title: "Source", crumb: "deployment" }, component: DeploymentSourcePage });
const logs = createRoute({ getParentRoute: () => service, path: "logs", validateSearch: logsSearch, staticData: { title: "Logs", panel: "logs" }, component: RuntimeLogsPage });
const instanceSearch = (s: Record<string, unknown>): MetricsSearch => {
  const i = Number(s.instance);
  return s.instance !== undefined && s.instance !== "" && Number.isInteger(i) && i >= 0 ? { instance: i } : {};
};
// Metrics became the Instances page of Observability (see PLATFORM_PLAN.md); the old URLs lead there.
const metrics = createRoute({ getParentRoute: () => service, path: "metrics", component: Outlet });
const metricsHome = createRoute({ getParentRoute: () => metrics, path: "/", beforeLoad: ({ params, search }) => { throw redirect({ to: `/${(params as { org: string }).org}/p/${(params as { projectId: string }).projectId}/s/${(params as { se: string }).se}/observability/instances`, search } as never); }, component: Outlet });
const metricsChart = createRoute({ getParentRoute: () => metrics, path: "$chart", beforeLoad: ({ params, search }) => { const p = params as { org: string; projectId: string; se: string; chart: string }; throw redirect({ to: `/${p.org}/p/${p.projectId}/s/${p.se}/observability/instances/${p.chart}`, search } as never); }, component: Outlet });
const tracesRoute: AnyRoute = createRoute({ getParentRoute: () => service, path: "traces", staticData: { title: "Traces", panel: "traces" }, component: TracesPage });
const instanceChart: AnyRoute = createRoute({ getParentRoute: () => service, path: "observability/instances/$chart", validateSearch: instanceSearch, staticData: { title: "Instances", panel: "observability", crumb: ["Observability", "Instances"] }, component: MetricsChartPage });
const routeDetail: AnyRoute = createRoute({ getParentRoute: () => service, path: "observability/services/route", staticData: { title: "Services", panel: "observability", crumb: ["Observability", "Services"] }, component: RouteDetailPage });
const notebookDetail = (parent: AnyRoute): AnyRoute => createRoute({ getParentRoute: () => parent, path: "observability/notebooks/$id", staticData: { title: "Notebooks", panel: "observability", crumb: ["Observability", "Notebooks"] }, component: NotebookPage });

const compute = createRoute({ getParentRoute: () => service, path: "compute", staticData: { title: "Compute" }, component: ComputePage });
const disk = createRoute({ getParentRoute: () => service, path: "disk", staticData: { title: "Disk" }, component: DiskPage });
const shell = createRoute({
  getParentRoute: () => service,
  path: "shell",
  validateSearch: (s: Record<string, unknown>): { instance?: number } => (s.instance !== undefined && s.instance !== "" && Number.isInteger(Number(s.instance)) && Number(s.instance) >= 0 ? { instance: Number(s.instance) } : {}),
  staticData: { title: "Shell" },
  component: ShellPage,
});

const connect = createRoute({ getParentRoute: () => service, path: "connect", staticData: { title: "Connect" }, component: ConnectPage });
const envPage = createRoute({ getParentRoute: () => service, path: "env", staticData: { title: "Environment Variables" }, component: EnvPage });
const domainsPage = createRoute({ getParentRoute: () => service, path: "domains", staticData: { title: "Domains" }, component: DomainsPage });

const svcSettings = createRoute({ getParentRoute: () => service, path: "settings", component: Outlet });
const svcPanel = { title: "Settings", panel: "service-settings" } as const;
const svcSettingsGeneral = createRoute({ getParentRoute: () => svcSettings, path: "/", staticData: svcPanel, component: ServiceGeneralPage });
const svcSettingsRuntime = createRoute({ getParentRoute: () => svcSettings, path: "runtime", staticData: svcPanel, component: ServiceRuntimePage });
const svcSettingsEnvironment = createRoute({ getParentRoute: () => svcSettings, path: "environment", staticData: svcPanel, component: ServiceEnvironmentPage });
const svcSettingsAdvanced = createRoute({ getParentRoute: () => svcSettings, path: "advanced", staticData: svcPanel, component: ServiceAdvancedPage });

/**
 * Routes for a platform area whose pages are not built yet: one per row of its panel (and any plain pages), so the sidebar,
 * the URLs and the top-bar crumbs work from the start. Later phases swap each `PlaceholderPage` for the real component.
 */
const SANDBOX_PAGES: Record<string, ComponentType> = { "": SandboxesOverview, snapshots: SandboxSnapshots };
const sandboxDetail = (parent: AnyRoute): AnyRoute => createRoute({ getParentRoute: () => parent, path: "sandboxes/$sbid", staticData: { title: "Sandboxes", panel: "sandboxes", crumb: ["Sandboxes", "Sandbox"] }, component: SandboxDetail as () => ReactElement });
const placeholders = (parent: AnyRoute, scope: "org" | "service", panels: { id: PanelId; spec: PanelSpec }[], plain: [path: string, title: string][] = []): AnyRoute[] => {
  const out: AnyRoute[] = [];
  for (const { id, spec } of panels) {
    const here = spec.base === "store" ? false : spec.base === "org" ? scope === "org" : spec.base === "service" ? scope === "service" : true;
    if (!here) continue;
    for (const l of spec.links) {
      if (!("to" in l) || (l.scopes && !l.scopes.includes(scope))) continue;
      out.push(createRoute({ getParentRoute: () => parent, path: l.to ? `${spec.area}/${l.to}` : spec.area, staticData: { title: l.to ? l.label : spec.title, panel: id, ...(l.to ? { crumb: [spec.title, l.label] } : {}) }, component: ((id === "sandboxes" ? SANDBOX_PAGES[l.to] : id === "observability" ? OBSERVABILITY_PAGES[l.to] : id === "firewall" ? FIREWALL_PAGES[l.to] : id === "cdn" ? CDN_PAGES[l.to] : undefined) ?? PlaceholderPage) as () => ReactElement, ...(id === "observability" && l.to === "instances" ? { validateSearch: instanceSearch } : {}) }));
    }
  }
  for (const [path, title] of plain) out.push(createRoute({ getParentRoute: () => parent, path, staticData: { title }, component: PlaceholderPage }));
  return out;
};
const platformPanels = (Object.entries(PLATFORM_PANELS) as [PanelId, PanelSpec][]).map(([id, spec]) => ({ id, spec }));
const storeRoutes = (parent: AnyRoute): AnyRoute[] => [
  createRoute({ getParentRoute: () => parent, path: "stores", staticData: { title: "Storage" }, component: StoresPage }),
  ...([["", StoreBlobs], ["/start", StoreStart], ["/projects", StoreProjects], ["/keys", StoreKeys], ["/settings", StoreSettings]] as const).map(([sub, component]) =>
    createRoute({ getParentRoute: () => parent, path: `stores/blob/$sid${sub}`, staticData: { title: "Storage", panel: "store", crumb: ["Storage", "Blob"] }, component: component as () => ReactElement }),
  ),
];
const orgPlatform = [...placeholders(org, "org", platformPanels), createRoute({ getParentRoute: () => org, path: "drives", staticData: { title: "Drives" }, component: DrivesPage }), sandboxDetail(org), ...storeRoutes(org), notebookDetail(org)];
const projectPlatform = [createRoute({ getParentRoute: () => project, path: "daemons", staticData: { title: "Daemons" }, component: DaemonsPage }), createRoute({ getParentRoute: () => project, path: "stores", staticData: { title: "Storage" }, component: StoresPage })];
const cdnSubpages: AnyRoute[] = CDN_SUBPAGES.map((c) => createRoute({ getParentRoute: () => service, path: `cdn/${c.path}`, staticData: { title: c.crumb[c.crumb.length - 1]!, panel: "cdn", crumb: c.crumb }, component: c.component as () => ReactElement }));
const analyticsRoute = createRoute({ getParentRoute: () => service, path: "analytics", staticData: { title: "Analytics" }, component: AnalyticsPage });
const insightsRoute = createRoute({ getParentRoute: () => service, path: "speed-insights", staticData: { title: "Speed Insights" }, component: SpeedInsightsPage });
const servicePlatform = [...placeholders(service, "service", platformPanels), ...cdnSubpages, analyticsRoute, insightsRoute, tracesRoute, instanceChart, routeDetail, notebookDetail(service)];

const tree = root.addChildren([
  login,
  signup,
  design,
  marketing.addChildren([landing, homePage, pricingPage, changelogPage, helpPage, docsRoot.addChildren([docsIndex, docsPage])]),
  authed.addChildren([accountRoot.addChildren(accountPages), org.addChildren([projects, importProject, activity, members, usage, audit, orgSettings, ...teamSettings, ...orgPlatform, project.addChildren([overview, projectActivity, ...projectPlatform, projectSettings.addChildren([settingsGeneral, settingsEnvironments, settingsHooks]), service.addChildren([serviceHome, deployments.addChildren([deploymentList, deployment.addChildren([deploymentHome, deploymentLogs, deploymentInstances, deploymentSource])]), logs, metrics.addChildren([metricsHome, metricsChart]), compute, disk, shell, connect, envPage, domainsPage, svcSettings.addChildren([svcSettingsGeneral, svcSettingsRuntime, svcSettingsEnvironment, svcSettingsAdvanced]), ...servicePlatform])])])]),
]);

export const makeRouter = (qc: QueryClient, history?: RouterHistory) => createRouter({ routeTree: tree, context: { qc }, defaultPreload: "intent", defaultErrorComponent: ErrorPage, history });

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
  /** What a route says about itself: the top-bar title, the sidebar panel it drills into, a breadcrumb style. */
  interface StaticDataRouteOption {
    title?: string;
    panel?: PanelId;
    /** `"deployment"` for the deployment pages; a list of names (`["Firewall","Rules"]`) shows `Firewall / Rules` in the top bar. */
    crumb?: "deployment" | string[];
  }
}
