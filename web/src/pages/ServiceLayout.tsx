import { Link, Outlet, useParams } from "@tanstack/react-router";
import { useServiceEnv, usePlan } from "../api/hooks";
import { Loading, ProblemBanner, StatusBadge } from "../components/ui";
import { features } from "../features";
import { buildNav } from "../features/registry";

/**
 * The frame of every service page: its name and state, and the navigation built from the
 * feature registry (Core, Monitor, Manage, Direct actions).
 */
export function ServiceLayout() {
  const { org, serviceEnvId } = useParams({ strict: false }) as { org: string; serviceEnvId: string };
  const se = useServiceEnv(org, serviceEnvId);
  const plan = usePlan(org);
  if (se.isPending) return <Loading what="Loading the service" />;
  if (se.error) return <ProblemBanner error={se.error} />;
  const nav = buildNav(features);
  return (
    <main className="service">
      <header>
        <h1>{se.data.service_name}</h1>
        <p className="muted">
          {se.data.environment_name} · {se.data.service_type} · <StatusBadge status={se.data.service_status} />
        </p>
      </header>
      <div className="service-body">
        <nav aria-label="Service">
          {nav.map((s) => (
            <section key={s.id}>
              <h2>{s.label}</h2>
              <ul>
                {s.items.map((f) => {
                  const locked = !!f.requires && plan.data?.features[f.requires] === false;
                  return (
                    <li key={f.id}>
                      <Link to={`/orgs/$org/services/$serviceEnvId/${f.path}` as "/orgs/$org/services/$serviceEnvId"} params={{ org, serviceEnvId }} activeProps={{ "aria-current": "page" }}>
                        {f.label}
                      </Link>
                      {locked ? <span className="badge muted" title="Not part of your plan">upgrade</span> : null}
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </nav>
        <section className="service-page">
          <Outlet />
        </section>
      </div>
    </main>
  );
}
