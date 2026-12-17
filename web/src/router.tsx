import {
  createRootRoute,
  createRoute,
  createRouter,
  Link,
  Navigate,
  Outlet,
  useParams,
  type RouterHistory,
} from "@tanstack/react-router";
import { ApiError } from "./api/client";
import { useOrgs, useMe, useSignOut } from "./api/hooks";
import { ProblemBanner, Loading } from "./components/ui";
import { UpgradeGate } from "./components/UpgradeGate";
import { features } from "./features";
import { HomePage, HostsPage, ImportPage, NotFoundPage, ProjectPage, ProjectsPage, SignInPage } from "./pages/pages";
import { ServiceLayout } from "./pages/ServiceLayout";
import type { Feature } from "./features/registry";

function Shell() {
  const me = useMe();
  const orgs = useOrgs();
  const signOut = useSignOut();
  const params = useParams({ strict: false }) as { org?: string };
  if (me.isPending) return <Loading />;
  if (me.error) {
    // Not signed in: the only page is the sign-in prompt. Any other failure is shown, not hidden.
    return me.error instanceof ApiError && me.error.isUnauthenticated ? (
      <SignInPage />
    ) : (
      <main>
        <ProblemBanner error={me.error} />
      </main>
    );
  }
  return (
    <>
      <header className="topbar">
        <Link to="/" className="brand">
          Transform
        </Link>
        <label className="org-switch">
          <span className="sr-only">Organization</span>
          <select
            aria-label="Organization"
            value={params.org ?? ""}
            onChange={(e) => {
              if (e.target.value) window.location.assign(`/orgs/${e.target.value}`);
            }}
          >
            <option value="">Choose an organization…</option>
            {orgs.data?.map((m) => (
              <option key={m.org.id} value={m.org.slug}>
                {m.org.name}
              </option>
            ))}
          </select>
        </label>
        {me.data.is_platform_admin ? <Link to="/hosts">Hosts</Link> : null}
        <span className="spacer" />
        <span className="muted">{me.data.user.display_name || me.data.user.username}</span>
        <button className="link" onClick={() => signOut.mutate()}>
          Sign out
        </button>
      </header>
      <Outlet />
    </>
  );
}

function GatedFeature({ feature }: { feature: Feature }) {
  const { org } = useParams({ strict: false }) as { org: string };
  const Page = feature.component;
  return feature.requires ? (
    <UpgradeGate org={org} feature={feature.requires}>
      <Page />
    </UpgradeGate>
  ) : (
    <Page />
  );
}

const rootRoute = createRootRoute({ component: Shell, notFoundComponent: NotFoundPage });
const homeRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: HomePage });
const orgRoute = createRoute({ getParentRoute: () => rootRoute, path: "/orgs/$org", component: ProjectsPage });
const importRoute = createRoute({ getParentRoute: () => rootRoute, path: "/orgs/$org/import", component: ImportPage });
const projectRoute = createRoute({ getParentRoute: () => rootRoute, path: "/orgs/$org/projects/$projectId", component: ProjectPage });
const hostsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/hosts", component: HostsPage });

const serviceRoute = createRoute({ getParentRoute: () => rootRoute, path: "/orgs/$org/services/$serviceEnvId", component: ServiceLayout });
const serviceIndex = createRoute({
  getParentRoute: () => serviceRoute,
  path: "/",
  component: function ServiceIndex() {
    const { org, serviceEnvId } = useParams({ strict: false }) as { org: string; serviceEnvId: string };
    const first = features[0];
    return first ? <Navigate to={`/orgs/$org/services/$serviceEnvId/${first.path}` as "/"} params={{ org, serviceEnvId }} replace /> : null;
  },
});
// One route per registered feature: this is where the registry becomes pages.
const featureRoutes = features.map((f) =>
  createRoute({ getParentRoute: () => serviceRoute, path: f.path, component: () => <GatedFeature feature={f} /> }),
);

const routeTree = rootRoute.addChildren([
  homeRoute,
  orgRoute,
  importRoute,
  projectRoute,
  hostsRoute,
  serviceRoute.addChildren([serviceIndex, ...featureRoutes]),
]);

export function makeRouter(history?: RouterHistory) {
  return createRouter({ routeTree, history, defaultPreload: "intent" });
}

export const router = makeRouter();

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
