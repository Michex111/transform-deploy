import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Copy, Ellipsis, ScrollText } from "lucide-react";
import { useBuild, useDeployment, useProject, usePushes } from "@/api/hooks";
import { ApiError } from "@/api/client";
import { Branch, Sha } from "@/components/app/commit-ref";
import { BuildLogPanel } from "@/components/app/build-log-panel";
import { EmptyState } from "@/components/app/empty-state";
import { Pill } from "@/components/app/pill";
import { StatusDot } from "@/components/app/status-dot";
import { StepIcon } from "@/components/app/step-icon";
import { StepRow } from "@/components/app/step-row";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { bytes, durationBetween, logTime, when } from "@/lib/format";
import { deploymentStatus, TRIGGER_LABEL } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const ROUTE = "/authed/$org/p/$projectId/deployments/$deploymentId" as const;

function KV({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="text-muted">{label}</div>
      <div className="mt-1 font-medium">{children}</div>
    </div>
  );
}

export function DeploymentDetailPage() {
  const { org, projectId, deploymentId } = useParams({ from: ROUTE });
  const { env } = useSearch({ from: ROUTE });
  const navigate = useNavigate();
  const qc = useQueryClient();
  const dq = useDeployment(org, deploymentId);
  const d = dq.data?.deployment;
  const build = useBuild(org, d?.build_id).data;
  const { selected } = useSelectedServiceEnv(org, projectId, env ?? dq.data?.deployment.service_env_id);
  const environments = useProject(org, projectId).data?.environments;
  const pushes = usePushes(org, projectId).data;

  if (dq.isError) {
    const notFound = dq.error instanceof ApiError && dq.error.status === 404;
    return (
      <div className="mx-auto max-w-5xl p-6">
        <EmptyState icon={<ScrollText />} title={notFound ? "Deployment not found" : "Couldn't load this deployment"} action={<Button onClick={() => void navigate({ to: "/$org/p/$projectId/deployments", params: { org, projectId }, search: {} })}>Back to deployments</Button>}>
          {(dq.error as Error).message}
        </EmptyState>
      </div>
    );
  }
  if (!d) {
    return (
      <div className="mx-auto max-w-5xl space-y-4 p-6">
        <Skeleton className="h-9 w-72" />
        <Skeleton className="h-64" />
        <Skeleton className="h-40" />
      </div>
    );
  }

  const s = deploymentStatus(d);
  const current = selected?.current_deployment_id === d.id;
  const push = d.push_id ? pushes?.get(d.push_id) : undefined;
  const branch = environments?.find((e) => e.id === selected?.environment_id)?.branch ?? "main";
  const failed = d.status === "failed" || build?.status === "failed";
  const running = d.status === "in_progress" || d.status === "pending";
  const dur = durationBetween(d.started_at, d.finished_at);
  const events = dq.data?.events ?? [];

  return (
    <div className="mx-auto max-w-5xl p-6">
      <nav aria-label="Breadcrumb" className="mb-4 flex items-center gap-2 text-muted">
        <Link to="/$org/p/$projectId/deployments" params={{ org, projectId }} search={{ env }} className="hover:text-fg">Deployments</Link>
        <span>/</span>
        <span className="font-mono text-fg">{d.id}</span>
      </nav>

      <div className="mb-6 flex gap-1" role="tablist" aria-label="Deployment sections">
        <span role="tab" aria-selected className="inline-flex h-8 items-center rounded-md bg-active px-3 font-medium">Deployment</span>
        <Link to="/$org/p/$projectId/logs" params={{ org, projectId }} search={{ env: selected?.id }} role="tab" className="inline-flex h-8 items-center rounded-md px-3 text-muted hover:bg-hover hover:text-fg">Logs</Link>
      </div>

      <section className="mb-4 rounded-md bg-surface shadow-card" aria-label="Deployment details">
        <div className="flex h-14 items-center justify-between px-4">
          <h2 className="font-semibold tracking-[var(--tracking-ui)]">Deployment Details</h2>
          <div className="flex items-center gap-2">
            <Button asChild variant="secondary"><Link to="/$org/p/$projectId/logs" params={{ org, projectId }} search={{ env: selected?.id }}><ScrollText strokeWidth={1.5} /> Logs</Link></Button>
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More actions"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => void navigator.clipboard?.writeText(d.sha)}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
                <MenuItem onSelect={() => void qc.invalidateQueries()}>Refresh</MenuItem>
              </MenuContent>
            </Menu>
          </div>
        </div>
        <div className="grid gap-6 border-t border-line p-4 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <div aria-hidden className="relative flex aspect-[16/10] items-end overflow-hidden rounded-md bg-[var(--ds-gray-100)] p-4 shadow-[inset_0_0_0_1px_var(--ds-ring)]">
            <div className="absolute inset-0 opacity-60 [background:radial-gradient(60%_80%_at_20%_10%,color-mix(in_srgb,var(--ds-blue-700)_35%,transparent),transparent),radial-gradient(50%_60%_at_90%_90%,color-mix(in_srgb,var(--ds-purple-700)_30%,transparent),transparent)]" />
            <div className="relative font-mono text-xs text-muted">{selected?.service_name ?? "service"} · {selected?.service_type}</div>
          </div>
          <div className="grid grid-cols-2 content-start gap-x-6 gap-y-5">
            <KV label="Created">{when(d.created_at)}{push ? <span className="font-normal text-muted"> by {push.pusher}</span> : null}</KV>
            <KV label="Status"><StatusDot {...s} /></KV>
            <KV label="Duration"><span className="num">{dur ?? "—"}</span></KV>
            <KV label="Environment"><span className="inline-flex items-center gap-2 capitalize">{selected?.environment_name ?? "—"}{current && <Pill solid className="h-5 text-[11px]">Current</Pill>}</span></KV>
            <KV label="Trigger">{TRIGGER_LABEL[d.trigger]}</KV>
            {build?.image_size ? <KV label="Image size"><span className="num">{bytes(build.image_size)}</span></KV> : <span />}
            <div className="col-span-2">
              <div className="text-muted">Source</div>
              <div className="mt-1 space-y-1 font-medium">
                <div><Branch name={branch} /></div>
                <div className="flex min-w-0 items-center gap-2"><Sha sha={d.sha} />{push && <span className="truncate font-sans font-normal text-muted">{push.message}</span>}</div>
              </div>
            </div>
            {d.error && <div className="col-span-2 rounded-md bg-red/10 px-3 py-2 text-red" role="alert">{d.error}</div>}
          </div>
        </div>
      </section>

      <section className="overflow-hidden rounded-md bg-surface shadow-card" aria-label="Deployment steps">
        <StepRow
          title="Build Logs"
          defaultOpen
          right={
            <>
              {build && <span className="num">{durationBetween(build.started_at, build.finished_at) ?? ""}</span>}
              <StepIcon state={failed ? "failed" : running ? "running" : build?.status === "succeeded" ? "done" : "pending"} />
            </>
          }
        >
          {build ? <BuildLogPanel org={org} build={build} /> : <div className="p-4"><Skeleton className="h-40" /></div>}
        </StepRow>
        <StepRow
          title="Deployment Summary"
          last
          right={<StepIcon state={d.status === "succeeded" ? "done" : failed ? "failed" : running ? "running" : "pending"} />}
        >
          <ol className="divide-y divide-line">
            {events.map((e) => (
              <li key={e.id} className="flex items-center gap-4 px-4 py-2.5">
                <time className="num font-mono text-[var(--ds-log-time)]">{logTime(e.created_at)}</time>
                <span className="font-medium capitalize">{e.kind}</span>
                <span className="text-muted">{e.message}</span>
              </li>
            ))}
            {events.length === 0 && <li className="px-4 py-3 text-muted">No events yet.</li>}
          </ol>
        </StepRow>
      </section>
    </div>
  );
}
