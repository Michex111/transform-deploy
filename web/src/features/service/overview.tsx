import { LoadError, LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { useParams } from "@tanstack/react-router";
import { Activity, AlertTriangle, ChevronDown, ChevronRight, Copy, Ellipsis, ExternalLink, Globe, Plus, Rocket, ScrollText, Undo2 } from "lucide-react";
import { useState } from "react";
import { useDeployments, useMetrics, usePendingReleases, useProject, usePushes } from "@/api/hooks";
import { ApiError } from "@/api/client";
import { useDomains, useEnv, useEvents } from "@/api/org";
import { useCreateDeployment, useInstances, useServiceSettings } from "@/api/service";
import { SleepBanner } from "@/features/compute/sleep";
import { PendingDot } from "@/features/deployments/pending";
import { Avatar } from "@/components/app/avatar";
import { Branch, Sha } from "@/components/app/commit-ref";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark } from "@/components/app/logo";
import { KV } from "@/components/app/kv";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { PreviewTile } from "@/components/app/preview-tile";
import { Sparkline } from "@/components/app/sparkline";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { SplitButton } from "@/components/ui/split-button";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { DomainSheet } from "@/features/create/domain-sheet";
import { cn } from "@/lib/cn";
import { describeEvent, TONE_CLASS } from "@/lib/events";
import { binarySize, number, when } from "@/lib/format";
import { avg, chartRows, last } from "@/lib/metrics";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { deploymentStatus, triggerLabel } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { RollbackSheet } from "./rollback-sheet";

const cap = (s: string) => s[0]?.toUpperCase() + s.slice(1);
const STATE_DOT: Record<string, string> = { running: "bg-teal", draining: "bg-amber", host_offline: "bg-red", stopped: "bg-[var(--ds-gray-600)]", unknown: "bg-[var(--ds-gray-600)]" };

/** "Configuration": the service's settings and where each value comes from, collapsed by default. */
function ConfigRow({ org, serviceEnvId }: { org: string; serviceEnvId: string }) {
  const [open, setOpen] = useState(false);
  const s = useServiceSettings(org, serviceEnvId).data;
  const overrides = s?.settings.filter((x) => x.from === "override").length ?? 0;
  return (
    <div className="border-t border-line">
      <button aria-expanded={open} onClick={() => setOpen(!open)} className="flex h-12 w-full items-center gap-2 px-4 text-left hover:bg-hover/50">
        <ChevronDown className={cn("size-4 text-muted transition-transform", !open && "-rotate-90")} strokeWidth={1.5} />
        <span className="font-medium tracking-[var(--tracking-ui)]">Configuration</span>
        {overrides > 0 && <span className="rounded-full bg-blue/10 px-2 py-0.5 text-xs font-medium text-blue-text">{overrides} {overrides === 1 ? "override" : "overrides"}</span>}
      </button>
      {open && (
        <ul aria-label="Settings" className="border-t border-line">
          {(s?.settings ?? []).map((x) => (
            <li key={x.key} className="flex items-center gap-4 border-b border-line px-4 py-2.5 last:border-0">
              <div className="min-w-0 flex-1"><div className="font-mono text-[13px]">{x.key}</div><div className="text-muted">{x.doc}</div></div>
              <span className="font-mono text-[13px]">{x.value}</span>
              <Pill className={cn("w-28 justify-center", x.from === "override" && "text-blue-text")}>{x.from === "transform.yaml" ? "transform.yaml" : x.from}</Pill>
            </li>
          ))}
          {!s && <li className="p-4"><Skeleton className="h-8" /></li>}
        </ul>
      )}
    </div>
  );
}

function MetricsCard({ org, projectId, se, isStatic }: { org: string; projectId: string; se: string; isStatic: boolean }) {
  const q = useMetrics(org, se, ["requests", "cpu", "status_5xx"], 3600);
  const series = q.data?.series ?? [];
  const row = (name: string, label: string, value: string, color?: string) => (
    <div key={name} className="grid grid-cols-[1fr_120px] items-center gap-4 py-2">
      <div><div className="text-muted">{label}</div><div className="num font-medium">{q.isLoading ? <Skeleton className="mt-1 h-4 w-14" /> : value}</div></div>
      <Sparkline data={chartRows(series, [name])} dataKey={name} color={color} />
    </div>
  );
  const get = (n: string) => series.find((s) => s.name === n);
  return (
    <NavLink href={isStatic ? paths.serviceArea(org, projectId, se, "observability") : paths.metrics(org, projectId, se)} aria-label="Metrics" className="block rounded-md outline-offset-2">
      <Card className="h-full transition-colors hover:bg-hover">
        <CardHeader><CardTitle>Metrics</CardTitle><span className="text-muted">Last hour</span></CardHeader>
        <div className="divide-y divide-line px-4 pb-2">
          {row("requests", "Requests", avg(get("requests")) === undefined ? "—" : number(avg(get("requests"))!, "per_second"))}
          {!isStatic && row("cpu", "CPU", last(get("cpu")) === undefined ? "—" : number(last(get("cpu"))!, "percent"))}
          {row("status_5xx", "Server errors", avg(get("status_5xx")) === undefined ? "—" : number(avg(get("status_5xx"))!, "per_second"), "var(--ds-red-700)")}
        </div>
      </Card>
    </NavLink>
  );
}

function InstancesCard({ org, se, href }: { org: string; se: string; href: string }) {
  const q = useInstances(org, se);
  const d = q.data;
  return (
    <Card aria-label="Instances" role="region">
      <CardHeader><CardTitle>Instances</CardTitle><NavLink href={href} aria-label="Open Compute" className="flex size-7 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"><ChevronRight className="size-4" strokeWidth={1.5} /></NavLink></CardHeader>
      <div className="px-4 pb-4">
        {q.isLoadingError ? <LoadError query={q} what="instances" /> : q.isLoading ? <Skeleton className="h-16" /> : d && d.instances.length > 0 ? (
          <>
            <div className="font-medium">{d.deployed} of {d.desired ?? d.deployed} running</div>
            <div className="text-muted">{d.instance_type} · {d.cpu} vCPU · {d.memory_bytes ? binarySize(d.memory_bytes) : "—"} each</div>
            <ul className="mt-3 divide-y divide-line">
              {d.instances.map((i) => (
                <li key={i.instance} className="flex items-center gap-3 py-2">
                  <span aria-hidden className={cn("size-1.5 rounded-full", STATE_DOT[i.state] ?? STATE_DOT.unknown)} />
                  <span className="font-mono text-[13px]">#{i.instance}</span>
                  <span className="capitalize">{i.state.replace("_", " ")}</span>
                  <span className="ml-auto text-muted">{i.host}</span>
                </li>
              ))}
            </ul>
          </>
        ) : <p className="text-muted">Nothing is running yet.</p>}
      </div>
    </Card>
  );
}

function DomainsCard({ domains, loading, canAdd, onAdd, href }: { href: string; loading: boolean; domains: { id: string; hostname: string; verified: boolean; url?: string; kind: string }[]; canAdd: boolean; onAdd: () => void }) {
  return (
    <Card aria-label="Domains" role="region">
      <CardHeader>
        <CardTitle>Domains</CardTitle>
        <div className="flex items-center gap-1">
          {canAdd && <Tooltip content="Add domain"><Button variant="ghost" size="icon" aria-label="Add domain" onClick={onAdd}><Plus strokeWidth={1.5} /></Button></Tooltip>}
          <NavLink href={href} aria-label="Manage domains" className="flex size-7 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"><ChevronRight className="size-4" strokeWidth={1.5} /></NavLink>
        </div>
      </CardHeader>
      <ul className="divide-y divide-line px-4 pb-2">
        {domains.map((d) => (
          <li key={d.id} className="flex items-center gap-2 py-2">
            <Globe className="size-4 text-muted" strokeWidth={1.5} aria-hidden />
            {d.url ? <a href={d.url} target="_blank" rel="noreferrer" className="inline-flex min-w-0 items-center gap-1.5 truncate hover:underline">{d.hostname}<ExternalLink className="size-3.5 text-muted" strokeWidth={1.5} /></a> : <span className="truncate">{d.hostname}</span>}
            {!d.verified && <Pill className="ml-auto text-amber">Unverified</Pill>}
          </li>
        ))}
        {domains.length === 0 && <li className="py-2 text-muted">{loading ? <Skeleton className="h-4 w-2/3" /> : "No domains yet."}</li>}
      </ul>
    </Card>
  );
}

function ActivityCard({ org, projectId, se }: { org: string; projectId: string; se: string }) {
  const q = useEvents(org, [], undefined, se);
  const items = (q.data?.pages[0]?.items ?? []).slice(0, 5);
  return (
    <Card aria-label="Recent activity" role="region">
      <CardHeader><CardTitle>Recent activity</CardTitle><NavLink href={paths.projectActivity(org, projectId)} className="text-muted hover:text-fg">View all</NavLink></CardHeader>
      <ul className="divide-y divide-line px-4 pb-2">
        {q.isLoadingError && <li><LoadError query={q} what="recent activity" /></li>}
        {q.isLoading && <li className="py-2"><Skeleton className="h-4 w-2/3" /></li>}
        {items.map((e) => {
          const v = describeEvent(e);
          return (
            <li key={e.id} className="flex items-start gap-2.5 py-2">
              <v.icon className={cn("mt-0.5 size-4 shrink-0", TONE_CLASS[v.tone])} strokeWidth={1.5} aria-hidden />
              <span className="min-w-0 flex-1 truncate">{v.text}</span>
              <time dateTime={e.created_at} className="shrink-0 text-muted">{when(e.created_at)}</time>
            </li>
          );
        })}
        {!q.isLoading && !q.isLoadingError && items.length === 0 && <li className="py-2 text-muted">Nothing yet.</li>}
      </ul>
    </Card>
  );
}

/** A service in one environment: what is live and how to act on it, then metrics, instances, domains and recent activity. */
export function ServiceOverviewPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const role = useRole(org);
  const { selected, missing } = useSelectedServiceEnv(org, projectId, se);
  const deps = useDeployments(org, selected?.id);
  const pushes = usePushes(org, projectId).data;
  const project = useProject(org, projectId).data;
  const domainsQ = useDomains(org, selected?.id);
  const domains = domainsQ.data ?? [];
  const env = useEnv(org, selected?.id).data;
  const create = useCreateDeployment(org, selected?.id);
  const [rollingBack, setRollingBack] = useState(false);
  const [addingDomain, setAddingDomain] = useState(false);


  const list = deps.data ?? [];
  const current = list.find((d) => d.id === selected?.current_deployment_id);
  const candidates = list.filter((d) => (d.status === "succeeded" || d.status === "superseded") && d.id !== current?.id && d.build_id !== current?.build_id);
  const push = current?.push_id ? pushes?.get(current.push_id) : undefined;
  const messageOf = (d: { push_id?: string | null }) => (d.push_id ? pushes?.get(d.push_id)?.message : undefined);
  const branch = project?.environments.find((e) => e.id === selected?.environment_id)?.branch ?? project?.project.default_branch ?? "main";
  const github = project && current ? `https://github.com/${project.project.full_name}/commit/${current.sha}` : undefined;
  const live = domains.filter((d) => d.verified && d.url);
  const isStatic = selected?.service_type === "static"; // no process, so no logs, instances or CPU to show
  const pending = usePendingReleases(org, projectId, selected, project ? branch : undefined, deps.data)[0];
  const arriving = pending && (!list[0] || pending.push.received_at > list[0].created_at) ? pending : undefined;
  if (missing) return <div className="mx-auto max-w-6xl p-6"><EmptyState icon={<Rocket />} title="Service not found">This service or environment no longer exists. Pick another from the switcher above.</EmptyState></div>;
  const developer = atLeast(role, "developer");
  const stale = selected?.service_type === "container" && !!env && env.deployed_version != null && env.deployed_version < env.version;
  const title = selected ? `${cap(selected.environment_name)} Deployment` : "Deployment";

  const redeploy = () => create.mutate({}, { onSuccess: () => toast.success("Redeploying with the current environment variables"), onError: (e) => toast.error(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't redeploy.") });

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title={selected?.service_name ?? "Service"} description={selected && <span className="capitalize">{selected.environment_name} · {selected.service_type}</span>} />

      {selected?.suspended && (
        <div role="status" className="mb-4 flex items-center gap-3 rounded-md bg-amber/10 px-4 py-3 text-amber">
          <AlertTriangle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden />
          <span className="flex-1">This service is suspended. Its addresses answer 503 and deployments wait.</span>
          <NavLink href={paths.serviceSettings(org, projectId, se, "advanced")} className="underline">Resume in Settings</NavLink>
        </div>
      )}
      {selected && <SleepBanner org={org} se={selected} />}
      {stale && (
        <div role="status" className="mb-4 flex items-center gap-3 rounded-md bg-amber/10 px-4 py-3 text-amber">
          <AlertTriangle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden />
          <span className="flex-1">Environment variables changed after this deployment started. Redeploy to apply them.</span>
          {developer && <Button size="sm" variant="secondary" disabled={create.isPending} onClick={redeploy}>Redeploy</Button>}
        </div>
      )}

      {arriving && (
        <div role="status" className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-md bg-surface px-4 py-3 shadow-card">
          <PendingDot r={arriving} />
          <span className="min-w-0 flex-1 truncate text-muted">{arriving.push.message}</span>
          <NavLink href={paths.deployments(org, projectId, se)} className="hover:underline">View in Deployments</NavLink>
        </div>
      )}
      <section aria-label="Current deployment" className="mb-6 overflow-hidden rounded-md bg-surface shadow-card">
        <div className="flex min-h-14 flex-wrap items-center justify-between gap-2 px-4 py-2">
          <h2 className="font-semibold tracking-[var(--tracking-ui)]">{title}</h2>
          {current && (
            <div className="flex flex-wrap items-center gap-2">
              {github && <Tooltip content="View commit on GitHub"><Button asChild variant="secondary" size="icon"><a href={github} target="_blank" rel="noreferrer" aria-label="View commit on GitHub"><GitHubMark className="size-4" /></a></Button></Tooltip>}
              {developer && (candidates.length > 0
                ? <Button variant="secondary" onClick={() => setRollingBack(true)}><Undo2 strokeWidth={1.5} /> Instant Rollback</Button>
                : <Tooltip content="There is no earlier deployment to roll back to"><span><Button variant="secondary" disabled><Undo2 strokeWidth={1.5} /> Instant Rollback</Button></span></Tooltip>)}
              {live[0]
                ? <SplitButton asChild menu={<><MenuLabel>Domains</MenuLabel>{live.map((d) => <MenuItem key={d.id} asChild><a href={d.url} target="_blank" rel="noreferrer">{d.hostname} <ExternalLink strokeWidth={1.5} /></a></MenuItem>)}<MenuSeparator /><MenuItem onSelect={() => void copyToast(live[0]!.url!, "Copied the URL")}>Copy URL <Copy strokeWidth={1.5} /></MenuItem></>}><a href={live[0].url} target="_blank" rel="noreferrer">Visit</a></SplitButton>
                : <Tooltip content="Add a domain to visit this service"><span><Button disabled>Visit</Button></span></Tooltip>}
              <Menu>
                <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More actions"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  {!isStatic && <MenuItem asChild><NavLink href={paths.logs(org, projectId, se)}>View Logs <ScrollText strokeWidth={1.5} /></NavLink></MenuItem>}
                  <MenuItem asChild><NavLink href={paths.deployment(org, projectId, se, current.id)}>View Deployment <Rocket strokeWidth={1.5} /></NavLink></MenuItem>
                  <MenuItem onSelect={() => void copyToast(current.sha, "Copied the commit SHA")}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
                </MenuContent>
              </Menu>
            </div>
          )}
        </div>

        {deps.isLoadingError ? <LoadErrorCard query={deps} what="deployments" /> : deps.isLoading || !selected ? (
          <div className="border-t border-line p-4"><Skeleton className="h-48" /></div>
        ) : !current ? (
          <div className="border-t border-line"><EmptyState icon={<Rocket />} title="Nothing is deployed yet">Push to <span className="font-mono">{branch}</span> to deploy this service{developer ? ", or start a deployment from Create New" : ""}.</EmptyState></div>
        ) : (
          <div className="grid gap-6 border-t border-line p-4 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <PreviewTile caption={`${selected.service_name} · ${selected.service_type}`} />
            <div className="relative grid grid-cols-2 content-start gap-x-6 gap-y-5">
              <NavLink href={isStatic ? paths.serviceArea(org, projectId, se, "observability") : paths.metrics(org, projectId, se)} aria-label="View metrics" className="absolute right-0 top-0 flex size-8 items-center justify-center rounded-full text-muted shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover hover:text-fg"><Activity className="size-4" strokeWidth={1.5} /></NavLink>
              <KV label="Deployment"><NavLink href={paths.deployment(org, projectId, se, current.id)} title={current.id} className="block truncate pr-10 font-mono text-[13px] hover:underline">{current.id}</NavLink></KV>
              <div />
              <KV label="Domains">
                <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  {domains.map((d) => (d.url ? <a key={d.id} href={d.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 hover:underline">{d.hostname}<ExternalLink className="size-3.5 text-muted" strokeWidth={1.5} /></a> : <span key={d.id}>{d.hostname}</span>))}
                  {domains.length === 0 && <span className="font-normal text-muted">None</span>}
                  {atLeast(role, "admin") && <Button variant="ghost" size="icon" aria-label="Add a domain" onClick={() => setAddingDomain(true)}><Plus strokeWidth={1.5} /></Button>}
                </span>
              </KV>
              <div />
              <KV label="Status"><StatusDot {...deploymentStatus(current)} /></KV>
              <KV label="Created"><span className="inline-flex items-center gap-2">{when(current.created_at)}{push && <><span className="font-normal text-muted">by</span><Avatar name={push.pusher} size={18} /></>}</span></KV>
              <div className="col-span-2">
                <div className="text-muted">Source</div>
                <div className="mt-1 space-y-1 font-medium">
                  <div><Branch name={branch} /></div>
                  <div className="flex min-w-0 items-center gap-2"><Sha sha={current.sha} /><span className="truncate font-sans font-normal text-muted">{push?.message ?? triggerLabel(current.trigger)}</span></div>
                </div>
              </div>
            </div>
          </div>
        )}

        {current && selected && <ConfigRow org={org} serviceEnvId={selected.id} />}

        <div className="flex min-h-14 flex-wrap items-center justify-between gap-3 border-t border-line bg-[var(--ds-gray-100)]/40 px-4 py-3 text-muted">
          <span>To update the {selected?.environment_name} deployment, push to <span className="font-mono text-fg">{branch}</span>.</span>
          <span className="flex gap-2">
            <Button asChild variant="secondary" size="sm"><NavLink href={paths.deployments(org, projectId, se)}><Rocket strokeWidth={1.5} /> Deployments</NavLink></Button>
            {!isStatic && <Button asChild variant="secondary" size="sm"><NavLink href={paths.logs(org, projectId, se)}><ScrollText strokeWidth={1.5} /> Logs</NavLink></Button>}
          </span>
        </div>
      </section>

      {selected && (
        <div className="grid gap-4 md:grid-cols-2">
          <MetricsCard org={org} projectId={projectId} se={selected.id} isStatic={isStatic} />
          {!isStatic && <InstancesCard org={org} se={selected.id} href={paths.compute(org, projectId, se)} />}
          <DomainsCard domains={domains} loading={!domainsQ.data && !domainsQ.isError} canAdd={atLeast(role, "admin")} onAdd={() => setAddingDomain(true)} href={paths.domains(org, projectId, se)} />
          <ActivityCard org={org} projectId={projectId} se={selected.id} />
        </div>
      )}

      {rollingBack && selected && <RollbackSheet org={org} serviceEnvId={selected.id} candidates={candidates} messageOf={messageOf} onClose={() => setRollingBack(false)} />}
      {addingDomain && <DomainSheet org={org} initial={{ projectId, se }} onClose={() => setAddingDomain(false)} />}
    </div>
  );
}
