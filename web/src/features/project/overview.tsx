import { useParams } from "@tanstack/react-router";
import { BarChart3, Rocket, ScrollText } from "lucide-react";
import { useDeployments, useMetrics, useProject } from "@/api/hooks";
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
import { Card, CardBody, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { durationBetween, number, when } from "@/lib/format";
import { avg, chartRows, last } from "@/lib/metrics";
import { paths } from "@/lib/paths";
import { deploymentStatus } from "@/lib/status";
import { useServiceEnvs } from "@/api/hooks";

const ROUTE = "/authed/$org/p/$projectId/" as const;

function ServiceCard({ org, projectId, se }: { org: string; projectId: string; se: ServiceEnv }) {
  const deps = useDeployments(org, se.id);
  const latest = deps.data?.[0];
  return (
    <Card>
      <CardHeader className="h-14">
        <CardTitle className="flex items-center gap-2">{se.service_name}<span className="font-normal text-muted">{se.service_type}</span></CardTitle>
        <Pill solid={se.environment_name === "production"} className="capitalize">{se.environment_name}</Pill>
      </CardHeader>
      <CardBody className="space-y-4 border-t border-line pt-4">
        {deps.isLoading ? <Skeleton className="h-10" /> : latest ? (
          <div className="grid grid-cols-2 gap-4">
            <div><div className="text-muted">Status</div><div className="mt-1 font-medium"><StatusDot {...deploymentStatus(latest)} /></div></div>
            <div><div className="text-muted">Updated</div><div className="num mt-1 font-medium">{when(latest.created_at)}{durationBetween(latest.started_at, latest.finished_at) ? <span className="font-normal text-muted"> · {durationBetween(latest.started_at, latest.finished_at)}</span> : null}</div></div>
            <div><div className="text-muted">Deployed commit</div><div className="mt-1 font-medium">{se.deployed_sha ? <Sha sha={se.deployed_sha} /> : "—"}</div></div>
            <div><div className="text-muted">Address</div><div className="mt-1 font-mono">{se.host ? `${se.host}${se.port ? `:${se.port}` : ""}` : "—"}</div></div>
          </div>
        ) : <p className="text-muted">Nothing deployed yet.</p>}
        <div className="flex gap-2">
          <Button asChild size="sm"><NavLink href={paths.deployments(org, projectId, se.id)}><Rocket strokeWidth={1.5} /> Deployments</NavLink></Button>
          <Button asChild size="sm"><NavLink href={paths.logs(org, projectId, se.id)}><ScrollText strokeWidth={1.5} /> Logs</NavLink></Button>
          <Button asChild size="sm"><NavLink href={paths.metrics(org, projectId, se.id)}><BarChart3 strokeWidth={1.5} /> Metrics</NavLink></Button>
        </div>
      </CardBody>
    </Card>
  );
}

export function OverviewPage() {
  const { org, projectId } = useParams({ from: ROUTE });
  const detail = useProject(org, projectId);
  const envsQ = useServiceEnvs(org, projectId);
  const all = envsQ.data ?? [];
  const isLoading = envsQ.isLoading;
  // The charts below show the production environment of the first service (the service console has its own).
  const selected = all.find((e) => e.environment_name === "production") ?? all[0];
  const m = useMetrics(org, selected?.id, ["requests", "cpu"], 3600);
  const series = m.data?.series ?? [];
  const req = series.find((s) => s.name === "requests");
  const cpu = series.find((s) => s.name === "cpu");

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title={detail.data?.project.full_name.split("/")[1] ?? "Project"}
        description={detail.data && <span className="inline-flex items-center gap-1.5"><GitHubMark className="size-3.5" />{detail.data.project.full_name} · deploys from <span className="font-mono">{detail.data.project.default_branch}</span></span>}
      />
      {isLoading ? (
        <div className="grid gap-4 md:grid-cols-2"><Skeleton className="h-60" /><Skeleton className="h-60" /></div>
      ) : all.length === 0 ? (
        <Card><EmptyState icon={<Rocket />} title="No services yet">Add a transform.yaml to the repository and push to create the first service.</EmptyState></Card>
      ) : (
        <>
          <h2 className="mb-3 font-semibold tracking-[var(--tracking-ui)]">Services</h2>
          <div className="mb-8 grid gap-4 md:grid-cols-2">{all.map((se) => <ServiceCard key={se.id} org={org} projectId={projectId} se={se} />)}</div>
          <h2 className="mb-3 font-semibold tracking-[var(--tracking-ui)]">{selected?.service_name} · {selected?.environment_name} · last hour</h2>
          <div className="grid gap-4 md:grid-cols-2">
            <ChartCard title="Requests" startLabel="1h ago" data={chartRows(series, ["requests"])} yFormat={(v) => number(v, "per_second")} series={[{ key: "requests", label: "Requests", color: "var(--ds-blue-700)", value: avg(req) === undefined ? "—" : number(avg(req)!, "per_second") }]} />
            <ChartCard title="CPU" startLabel="1h ago" data={chartRows(series, ["cpu"])} yFormat={(v) => number(v, "percent")} series={[{ key: "cpu", label: "CPU", color: "var(--ds-blue-700)", value: last(cpu) === undefined ? "—" : number(last(cpu)!, "percent") }]} />
          </div>
        </>
      )}
    </div>
  );
}
