import { projectName } from "@/lib/project";
import { LoadErrorCard } from "@/components/app/load-error";
import { useQueryClient } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { BarChart3, Ellipsis, ExternalLink, History, Rocket, ScrollText, Settings } from "lucide-react";
import { useState } from "react";
import { ApiError } from "@/api/client";
import { useDeployments, useMetrics, usePendingReleases, useProject } from "@/api/hooks";
import { useDeployProject } from "@/api/org";
import type { ServiceEnv } from "@/api/types";
import { ChartCard } from "@/components/app/chart-card";
import { Sha } from "@/components/app/commit-ref";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark } from "@/components/app/logo";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { SplitButton } from "@/components/ui/split-button";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { DeploySheet } from "@/features/create/deploy-sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { PendingDot } from "@/features/deployments/pending";
import { followDeploy } from "@/lib/follow-deploy";
import { cn } from "@/lib/cn";
import { number, when } from "@/lib/format";
import { avg, chartRows, last } from "@/lib/metrics";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { deploymentStatus } from "@/lib/status";
import { useServiceEnvs } from "@/api/hooks";

/** One environment of a service: its status, commit and time. The row opens the service's deployments. */
function EnvRow({ org, projectId, se, branch }: { org: string; projectId: string; se: ServiceEnv; branch?: string }) {
  const deployments = useDeployments(org, se.id);
  const latest = deployments.data?.[0];
  const pending = usePendingReleases(org, projectId, se, branch, deployments.data)[0];
  // A release on its way says more than the last one that arrived.
  const next = pending && (!latest || pending.push.received_at > latest.created_at) ? pending : undefined;
  const isStatic = se.service_type === "static";
  return (
    <div className="relative flex h-12 items-center gap-3 border-t border-line px-4 first:border-0 hover:bg-hover/50">
      <NavLink href={paths.service(org, projectId, se.id)} className="absolute inset-0" aria-label={`Open ${se.service_name} in ${se.environment_name}`} />
      <Pill solid={se.environment_name === "production"} className="w-24 shrink-0 justify-center capitalize">{se.environment_name}</Pill>
      <span className="min-w-0 flex-1 truncate whitespace-nowrap">{next ? <PendingDot r={next} /> : se.sleeping ? <StatusDot status="sleeping" className="text-fg" /> : latest ? <StatusDot {...deploymentStatus(latest)} className="text-fg" /> : deployments.isLoading ? <Skeleton className="h-4 w-20" /> : <span className="text-muted">Not deployed</span>}</span>
      <span className="hidden w-20 shrink-0 @md:block">{next ? <Sha sha={next.push.after_sha} /> : latest?.status === "in_progress" || latest?.status === "pending" ? <Sha sha={latest.sha} /> : se.deployed_sha ? <Sha sha={se.deployed_sha} /> : null}</span>
      <span className="num hidden w-16 shrink-0 whitespace-nowrap text-right text-muted @sm:block">{next ? when(next.push.received_at) : latest ? when(latest.created_at) : ""}</span>
      <Menu>
        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${se.service_name} in ${se.environment_name}`} className="relative"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent>
          <MenuItem asChild><NavLink href={paths.deployments(org, projectId, se.id)}>Deployments <Rocket strokeWidth={1.5} /></NavLink></MenuItem>
          {!isStatic && <MenuItem asChild><NavLink href={paths.logs(org, projectId, se.id)}>Logs <ScrollText strokeWidth={1.5} /></NavLink></MenuItem>}
          <MenuItem asChild><NavLink href={isStatic ? paths.serviceArea(org, projectId, se.id, "observability") : paths.metrics(org, projectId, se.id)}>Metrics <BarChart3 strokeWidth={1.5} /></NavLink></MenuItem>
        </MenuContent>
      </Menu>
    </div>
  );
}

/** A service with a row for each environment it runs in. */
function ServiceCard({ org, projectId, name, envs, branches }: { org: string; projectId: string; name: string; envs: ServiceEnv[]; branches: Map<string, string> }) {
  return (
    <Card aria-label={name} role="region">
      <CardHeader className="h-14">
        <CardTitle className="flex items-center gap-2">{name}<span className="font-normal text-muted">{envs[0]?.service_type}</span></CardTitle>
      </CardHeader>
      <div className="@container border-t border-line">{envs.map((se) => <EnvRow key={se.id} org={org} projectId={projectId} se={se} branch={branches.get(se.environment_id)} />)}</div>
    </Card>
  );
}

export function OverviewPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const role = useRole(org);
  const detail = useProject(org, projectId);
  const envsQ = useServiceEnvs(org, projectId);
  const deploy = useDeployProject(org, projectId);
  const qc = useQueryClient();
  const [choosing, setChoosing] = useState(false);
  const all = envsQ.data ?? [];
  const isLoading = envsQ.isLoading;
  const project = detail.data?.project;
  const environments = detail.data?.environments ?? [];
  const github = project ? `https://github.com/${project.full_name}` : undefined;
  const services = [...new Set(all.map((e) => e.service_name))].map((name) => ({ name, envs: all.filter((e) => e.service_name === name) }));
  // The charts below show the production environment of the first service (the service console has its own).
  // A container if there is one: a static site has traffic but no CPU to chart.
  const production = all.filter((e) => e.environment_name === "production");
  const selected = production.find((e) => e.service_type === "container") ?? production[0] ?? all[0];
  const hasCpu = selected?.service_type === "container";
  const m = useMetrics(org, selected?.id, ["requests", "cpu"], 3600);
  const series = m.data?.series ?? [];
  const req = series.find((s) => s.name === "requests");
  const cpu = series.find((s) => s.name === "cpu");

  const quickDeploy = (environment: string) =>
    deploy.mutate({ environment }, { onSuccess: (r) => { toast.success(`Deploying ${r.sha.slice(0, 7)} to ${environment}`); void followDeploy(qc, { org, projectId, pushId: r.push_id, environment }); }, onError: (e) => toast.error(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't start the deployment.") });

  const actions = (
    <>
      {github && <Tooltip content="Open on GitHub"><Button asChild variant="secondary" size="icon"><a href={github} target="_blank" rel="noreferrer" aria-label="Open on GitHub"><GitHubMark className="size-4" /></a></Button></Tooltip>}
      {atLeast(role, "developer") && (
        <SplitButton onClick={() => setChoosing(true)} menu={
          <>
            <MenuLabel>Deploy now</MenuLabel>
            {environments.map((e) => <MenuItem key={e.id} onSelect={() => quickDeploy(e.name)}>Deploy {e.name} <Rocket strokeWidth={1.5} /></MenuItem>)}
            <MenuSeparator />
            <MenuItem onSelect={() => setChoosing(true)}>Choose services…</MenuItem>
          </>
        }>Deploy</SplitButton>
      )}
      <Menu>
        <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More actions"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent>
          {github && <MenuItem asChild><a href={github} target="_blank" rel="noreferrer">View on GitHub <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
          <MenuItem asChild><NavLink href={paths.projectActivity(org, projectId)}>Activity <History strokeWidth={1.5} /></NavLink></MenuItem>
          <MenuSeparator />
          <MenuItem asChild><NavLink href={paths.projectSettings(org, projectId)}>Settings <Settings strokeWidth={1.5} /></NavLink></MenuItem>
        </MenuContent>
      </Menu>
    </>
  );

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title={project ? projectName(project) : "Project"}
        description={project && <span className="inline-flex items-center gap-1.5"><GitHubMark className="size-3.5" />{project.full_name} · deploys from <span className="font-mono">{project.default_branch}</span></span>}
        actions={actions}
      />
      {envsQ.isLoadingError ? <LoadErrorCard query={envsQ} what="services" /> : isLoading ? (
        <div className="grid gap-4 md:grid-cols-2"><Skeleton className="h-60" /><Skeleton className="h-60" /></div>
      ) : all.length === 0 ? (
        <Card><EmptyState icon={<Rocket />} title="No services yet">Add a transform.yaml to the repository and push to create the first service.</EmptyState></Card>
      ) : (
        <>
          <h2 className="mb-3 font-semibold tracking-[var(--tracking-ui)]">Services</h2>
          <div className="mb-8 grid gap-4 md:grid-cols-2">{services.map((s) => <ServiceCard key={s.name} org={org} projectId={projectId} name={s.name} envs={s.envs} branches={new Map(environments.map((e) => [e.id, e.branch]))} />)}</div>
          <h2 className="mb-3 font-semibold tracking-[var(--tracking-ui)]">{selected?.service_name} · {selected?.environment_name} · last hour</h2>
          <div className={cn("grid gap-4", hasCpu && "md:grid-cols-2")}>
            <ChartCard title="Requests" startLabel="1h ago" data={chartRows(series, ["requests"])} yFormat={(v) => number(v, "per_second")} series={[{ key: "requests", label: "Requests", color: "var(--ds-blue-700)", value: avg(req) === undefined ? "—" : number(avg(req)!, "per_second") }]} />
            {hasCpu && <ChartCard title="CPU" startLabel="1h ago" data={chartRows(series, ["cpu"])} yFormat={(v) => number(v, "percent")} series={[{ key: "cpu", label: "CPU", color: "var(--ds-blue-700)", value: last(cpu) === undefined ? "—" : number(last(cpu)!, "percent") }]} />}
          </div>
        </>
      )}
      {choosing && <DeploySheet org={org} initial={{ projectId }} onClose={() => setChoosing(false)} />}
    </div>
  );
}
