import { useQueries } from "@tanstack/react-query";
import { get } from "@/api/client";
import type { Deployment, Domain, Project, Push, ServiceEnv } from "@/api/types";

const o = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export interface Preview {
  env: ServiceEnv;
  deployment: Deployment;
  message?: string;
}

/** Everything the team home shows about one project. */
export interface ProjectSummary {
  project: Project;
  loading: boolean;
  domainLoading: boolean;
  envs: ServiceEnv[];
  /** The production service the card speaks for. */
  prod?: ServiceEnv;
  latest?: Deployment;
  message?: string;
  domain?: string;
  customDomain?: boolean;
  services?: number;
  /** The newest deployment of each service outside production. */
  previews: Preview[];
  /** When anything last happened here: the newest deployment, else when it was imported. */
  activity: string;
}

/**
 * The summaries of all projects, gathered in one place so the list can be sorted by activity and the side panel can show
 * previews across projects. The query keys are the ones the other pages use, so what is loaded here is reused there.
 */
export function useProjectSummaries(org: string, projects: Project[]): ProjectSummary[] {
  const envQs = useQueries({
    queries: projects.map((p) => ({ queryKey: ["service-envs", org, p.id, false], queryFn: () => get<{ items: ServiceEnv[] }>(`${o(org)}/projects/${p.id}/service-envs`).then((r) => r.items) })),
  });
  const pushQs = useQueries({
    queries: projects.map((p) => ({ queryKey: ["pushes", org, p.id], staleTime: 60_000, queryFn: () => get<{ items: Push[] }>(`${o(org)}/projects/${p.id}/pushes`).then((r) => new Map(r.items.map((x) => [x.id, x]))) })),
  });
  const all = envQs.flatMap((q) => q.data ?? []);
  const depQs = useQueries({
    queries: all.map((e) => ({ queryKey: ["deployments", org, e.id], queryFn: () => get<{ items: Deployment[] }>(`${o(org)}/service-envs/${e.id}/deployments`).then((r) => r.items) })),
  });
  const prods = envQs.map((q) => q.data?.find((e) => e.environment_name === "production") ?? q.data?.[0]);
  const domainQs = useQueries({
    queries: prods.map((e, i) => ({ queryKey: ["domains", org, e?.id ?? `none-${i}`], enabled: !!e, queryFn: () => get<{ items: Domain[] }>(`${o(org)}/service-envs/${e!.id}/domains`).then((r) => r.items) })),
  });
  const loadingOf = new Map(all.map((e, i) => [e.id, depQs[i]?.isLoading ?? true]));
  const latestOf = new Map(all.map((e, i) => [e.id, depQs[i]?.data?.[0]]));

  return projects.map((project, i) => {
    const envs = envQs[i]?.data ?? [];
    const prod = prods[i];
    const pushes = pushQs[i]?.data;
    const msg = (d?: Deployment) => (d?.push_id ? pushes?.get(d.push_id)?.message : undefined);
    const latest = prod ? latestOf.get(prod.id) : undefined;
    const domains = domainQs[i]?.data;
    const previews = envs.flatMap((env) => {
      const deployment = env.environment_name === "production" ? undefined : latestOf.get(env.id);
      return deployment ? [{ env, deployment, message: msg(deployment) }] : [];
    });
    const times = [project.created_at, ...envs.map((e) => latestOf.get(e.id)?.created_at ?? "")].sort();
    return {
      project,
      loading: (envQs[i]?.isLoading ?? true) || (!!prod && !!loadingOf.get(prod.id)),
      domainLoading: (envQs[i]?.isLoading ?? true) || (!!prod && (domainQs[i]?.isLoading ?? true)),
      envs,
      prod,
      latest,
      message: msg(latest),
      domain: domains?.find((d) => d.verified)?.hostname ?? domains?.[0]?.hostname,
      customDomain: domains?.some((d) => d.kind === "custom" && d.verified),
      services: envQs[i]?.data ? new Set(envs.map((e) => e.service_name)).size : undefined,
      previews,
      activity: times[times.length - 1]!,
    };
  });
}
