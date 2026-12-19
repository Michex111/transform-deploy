import type { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, Link, Outlet, redirect, type RouterHistory } from "@tanstack/react-router";
import { ApiError } from "@/api/client";
import { meQuery } from "@/api/hooks";
import { AppShell } from "@/components/app/app-shell";
import { EmptyState } from "@/components/app/empty-state";
import { Button } from "@/components/ui/button";
import { FileQuestion } from "lucide-react";
import { LoginPage, SignupPage } from "@/pages/auth";
import { DeploymentDetailPage } from "@/pages/deployment-detail";
import { DeploymentsPage } from "@/pages/deployments";
import { DesignPage } from "@/pages/design";
import { MetricsPage } from "@/pages/metrics";
import { OverviewPage } from "@/pages/overview";
import { ProjectsPage } from "@/pages/projects";
import { RuntimeLogsPage } from "@/pages/runtime-logs";

const envSearch = (s: Record<string, unknown>): { env?: string } => (typeof s.env === "string" ? { env: s.env } : {});
const authSearch = (s: Record<string, unknown>): { return_to?: string } => (typeof s.return_to === "string" && s.return_to.startsWith("/") ? { return_to: s.return_to } : {});

const root = createRootRouteWithContext<{ qc: QueryClient }>()({
  component: Outlet,
  notFoundComponent: () => (
    <div className="flex min-h-screen items-center justify-center">
      <EmptyState icon={<FileQuestion />} title="Page not found" action={<Button asChild variant="primary"><Link to="/">Go home</Link></Button>}>There is nothing at this address.</EmptyState>
    </div>
  ),
});

const login = createRoute({ getParentRoute: () => root, path: "/login", validateSearch: authSearch, component: LoginPage });
const signup = createRoute({ getParentRoute: () => root, path: "/signup", validateSearch: authSearch, component: SignupPage });
const design = createRoute({ getParentRoute: () => root, path: "/design", component: DesignPage });

// Everything below needs a signed-in user; a 401 sends them to /login and back afterwards.
const authed = createRoute({
  getParentRoute: () => root,
  id: "authed",
  component: AppShell,
  beforeLoad: async ({ context, location }) => {
    try {
      await context.qc.ensureQueryData(meQuery);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) throw redirect({ to: "/login", search: { return_to: location.href } });
      throw e;
    }
  },
});

const home = createRoute({
  getParentRoute: () => authed,
  path: "/",
  beforeLoad: async ({ context }) => {
    const me = await context.qc.ensureQueryData(meQuery);
    const first = me.orgs[0]?.org.slug;
    if (first) throw redirect({ to: "/$org", params: { org: first } });
  },
  component: () => <EmptyState icon={<FileQuestion />} title="No organization yet">Ask an owner to add you to an organization, or create one from the CLI.</EmptyState>,
});

const org = createRoute({ getParentRoute: () => authed, path: "$org", component: Outlet });
const projects = createRoute({ getParentRoute: () => org, path: "/", component: ProjectsPage });
const project = createRoute({ getParentRoute: () => org, path: "p/$projectId", component: Outlet });
const overview = createRoute({ getParentRoute: () => project, path: "/", validateSearch: envSearch, component: OverviewPage });
const deployments = createRoute({ getParentRoute: () => project, path: "deployments", component: Outlet });
const deploymentList = createRoute({ getParentRoute: () => deployments, path: "/", validateSearch: envSearch, component: DeploymentsPage });
const deployment = createRoute({ getParentRoute: () => deployments, path: "$deploymentId", validateSearch: envSearch, component: DeploymentDetailPage });
const logs = createRoute({ getParentRoute: () => project, path: "logs", validateSearch: envSearch, component: RuntimeLogsPage });
const metrics = createRoute({ getParentRoute: () => project, path: "metrics", validateSearch: envSearch, component: MetricsPage });

const tree = root.addChildren([
  login,
  signup,
  design,
  authed.addChildren([home, org.addChildren([projects, project.addChildren([overview, deployments.addChildren([deploymentList, deployment]), logs, metrics])])]),
]);

export const makeRouter = (qc: QueryClient, history?: RouterHistory) => createRouter({ routeTree: tree, context: { qc }, defaultPreload: "intent", history });

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}
