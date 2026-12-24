import { copyToast } from "@/lib/copy";
import { useQueryClient } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { Copy, Ellipsis, ExternalLink, ScrollText, Share2 } from "lucide-react";
import { useState } from "react";
import { useBuild, useDeployment, useDeployments, useProject, usePushes } from "@/api/hooks";
import { useDomains } from "@/api/org";
import { useCancelBuild } from "@/api/service";
import { BuildLogPanel } from "@/components/app/build-log-panel";
import { Branch, Sha } from "@/components/app/commit-ref";
import { KV } from "@/components/app/kv";
import { NavLink } from "@/components/app/nav-link";
import { Pill } from "@/components/app/pill";
import { PreviewTile } from "@/components/app/preview-tile";
import { StatusDot } from "@/components/app/status-dot";
import { StepIcon } from "@/components/app/step-icon";
import { StepRow } from "@/components/app/step-row";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { SplitButton } from "@/components/ui/split-button";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { bytes, durationBetween, logTime, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { deploymentStatus, triggerLabel } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { useDeploymentActions } from "./actions";
import { TargetList } from "./targets";

/** The Deployment tab: what this deployment is and how to act on it, then its build, instances and events. */
export function DeploymentDetailPage() {
  const { org = "", projectId = "", se = "", deploymentId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const qc = useQueryClient();
  const detail = useDeployment(org, deploymentId).data;
  const d = detail?.deployment;
  const build = useBuild(org, d?.build_id).data;
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const project = useProject(org, projectId).data;
  const pushes = usePushes(org, projectId).data;
  const domainsQ = useDomains(org, selected?.id);
  const domains = domainsQ.data ?? [];
  const all = useDeployments(org, selected?.id).data ?? [];
  const { forDeployment, dialog, developer } = useDeploymentActions(org, selected, all);
  const cancelBuild = useCancelBuild(org);
  const [stopping, setStopping] = useState(false);

  if (!d || !detail) return null; // the layout shows the skeleton and the errors

  const s = deploymentStatus(d);
  const current = selected?.current_deployment_id === d.id;
  const push = d.push_id ? pushes?.get(d.push_id) : undefined;
  const branch = project?.environments.find((e) => e.id === selected?.environment_id)?.branch ?? "main";
  const failed = d.status === "failed" || build?.status === "failed";
  const running = d.status === "in_progress" || d.status === "pending";
  const dur = durationBetween(d.started_at, d.finished_at);
  const events = detail.events;
  const live = domains.filter((x) => x.verified && x.url);
  const isStatic = selected?.service_type === "static"; // files on the edge: no runtime logs, no instances
  const act = forDeployment(d);
  const github = project ? `https://github.com/${project.project.full_name}/commit/${d.sha}` : undefined;
  const hasChange = act.redeploy || act.switchTo || act.cancel;

  return (
    <div className="mx-auto max-w-5xl p-6">
      <section className="mb-4 rounded-md bg-surface shadow-card" aria-label="Deployment details">
        <div className="flex min-h-14 flex-wrap items-center justify-between gap-2 px-4 py-2">
          <h2 className="font-semibold tracking-[var(--tracking-ui)]">Deployment Details</h2>
          <div className="flex items-center gap-2">
            <Button variant="secondary" onClick={() => void copyToast(location.href, "Copied a link to this deployment")}><Share2 strokeWidth={1.5} /> Share</Button>
            {!isStatic && <Button asChild variant="secondary"><NavLink href={paths.deploymentTab(org, projectId, se, d.id, "logs")}><ScrollText strokeWidth={1.5} /> Logs</NavLink></Button>}
            {current && (live[0]
              ? <SplitButton asChild menu={<><MenuLabel>Domains</MenuLabel>{live.map((x) => <MenuItem key={x.id} asChild><a href={x.url} target="_blank" rel="noreferrer">{x.hostname} <ExternalLink strokeWidth={1.5} /></a></MenuItem>)}</>}><a href={live[0].url} target="_blank" rel="noreferrer">Visit</a></SplitButton>
              : <Tooltip content={domainsQ.isLoading ? "Looking for its address" : "Add a domain to visit this service"}><span><Button disabled>Visit</Button></span></Tooltip>)}
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More actions"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                {act.switchTo && <MenuItem onSelect={act.switchTo.run}>{act.switchTo.label}</MenuItem>}
                {act.redeploy && <MenuItem onSelect={act.redeploy}>Redeploy</MenuItem>}
                {act.cancel && <MenuItem className="text-red" onSelect={act.cancel}>Cancel Deployment</MenuItem>}
                {hasChange && <MenuSeparator />}
                <MenuItem asChild><NavLink href={paths.deploymentTab(org, projectId, se, d.id, "source")}>View Source</NavLink></MenuItem>
                <MenuItem onSelect={() => void copyToast(d.id, "Copied the deployment ID")}>Copy ID <Copy strokeWidth={1.5} /></MenuItem>
                {github && <MenuItem asChild><a href={github} target="_blank" rel="noreferrer">View on GitHub <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
                <MenuItem onSelect={() => void copyToast(d.sha, "Copied the commit SHA")}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
                <MenuItem onSelect={() => void qc.invalidateQueries()}>Refresh</MenuItem>
              </MenuContent>
            </Menu>
          </div>
        </div>
        <div className="grid gap-6 border-t border-line p-4 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <PreviewTile caption={`${selected?.service_name ?? "service"} · ${selected?.service_type ?? ""}`} />
          <div className="grid grid-cols-2 content-start gap-x-6 gap-y-5">
            <KV label="Created">{when(d.created_at)}{push ? <span className="font-normal text-muted"> by {push.pusher}</span> : null}</KV>
            <KV label="Status"><StatusDot {...s} /></KV>
            <KV label="Duration"><span className="num">{dur ?? "—"}</span></KV>
            <KV label="Environment"><span className="inline-flex items-center gap-2 capitalize">{selected?.environment_name ?? "—"}{current && <Pill solid className="h-5 text-[11px]">Current</Pill>}</span></KV>
            <KV label="Trigger">{triggerLabel(d.trigger)}</KV>
            {build?.image_size ? <KV label="Image size"><span className="num">{bytes(build.image_size)}</span></KV> : <span />}
            {current && domains.length > 0 && (
              <div className="col-span-2">
                <div className="text-muted">Domains</div>
                <ul className="mt-1 space-y-0.5 font-medium">
                  {domains.map((x) => <li key={x.id} className="truncate">{x.url ? <a href={x.url} target="_blank" rel="noreferrer" className="hover:underline">{x.hostname}</a> : <span className="text-muted">{x.hostname} (waiting for DNS)</span>}</li>)}
                </ul>
              </div>
            )}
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
          {build && developer && (build.status === "running" || build.status === "queued") && (
            <div className="flex items-center justify-between border-b border-line px-4 py-2">
              <span className="text-muted">This build is still running.</span>
              <Button size="sm" variant="secondary" onClick={() => setStopping(true)}>Cancel Build</Button>
            </div>
          )}
          {build ? <BuildLogPanel org={org} build={build} /> : <div className="p-4"><Skeleton className="h-40" /></div>}
        </StepRow>
        {push && (
          <StepRow
            title="Checks"
            right={<><span className="num capitalize">{push.status}</span><StepIcon state={push.status === "failed" ? "failed" : push.status === "resolved" || push.status === "ignored" ? "done" : "running"} /></>}
          >
            <ul className="divide-y divide-line">
              {push.error && <li role="alert" className="px-4 py-2.5 text-red">{push.error}</li>}
              {push.decisions.filter((x) => !selected || (x.service === selected.service_name && x.environment === selected.environment_name)).map((x) => (
                <li key={`${x.service}/${x.environment}`} className="flex gap-4 px-4 py-2.5">
                  <span className="font-medium">{x.service} · {x.environment}</span>
                  <span className="capitalize text-muted">{x.outcome}</span>
                  <span className="min-w-0 flex-1 truncate text-muted">{x.reason}</span>
                </li>
              ))}
              {!push.error && push.decisions.length === 0 && <li className="px-4 py-2.5 text-muted">Nothing was checked for this commit.</li>}
            </ul>
          </StepRow>
        )}
        {!isStatic && <StepRow
          title="Deploy Targets"
          right={
            <>
              <span className="num">{detail.targets.length > 0 ? `${detail.targets.length} ${detail.targets.length === 1 ? "instance" : "instances"}` : ""}</span>
              <StepIcon state={failed || detail.targets.some((t) => t.status === "failed") ? "failed" : running ? "running" : d.status === "succeeded" ? "done" : "pending"} />
            </>
          }
        >
          <TargetList targets={detail.targets} waiting={running} />
        </StepRow>}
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

      {dialog}
      <ConfirmDialog
        open={stopping}
        onOpenChange={setStopping}
        title="Cancel this build?"
        description="Stops the build and cancels the deployment waiting on it. The release that is running stays live."
        confirmLabel="Cancel Build"
        tone="danger"
        onConfirm={async () => {
          await cancelBuild.mutateAsync(d.build_id);
          toast.success("Build canceled");
        }}
      />
    </div>
  );
}
