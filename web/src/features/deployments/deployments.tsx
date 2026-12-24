import { useDomains } from "@/api/org";
import { LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { useParams, useSearch } from "@tanstack/react-router";
import { Copy, Ellipsis, ExternalLink, Rocket } from "lucide-react";
import { useState } from "react";
import { useDeployments, usePendingReleases, useProject, usePushes } from "@/api/hooks";
import { useOrgPlan } from "@/api/org";
import type { Deployment } from "@/api/types";
import { Avatar } from "@/components/app/avatar";
import { Branch, Sha } from "@/components/app/commit-ref";
import { EmptyState } from "@/components/app/empty-state";
import { FilterPill } from "@/components/app/filter-pill";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { InfoDialog } from "@/components/ui/confirm";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { DeploySheet } from "@/features/create/deploy-sheet";
import { durationBetween, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { csv, toCsv, useSetSearch } from "@/lib/search";
import { deploymentStatus, triggerLabel } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { useDeploymentActions, type DeploymentActions } from "./actions";
import { BuildSheet, PendingRow } from "./pending";
import { FilterPopover, SINCE_OPTIONS, STATUS_FACETS, TRIGGER_FACETS, type FilterPatch } from "./filter-popover";

const PAGE = 20;
const MAX_PAGE = 100; // the control plane serves no more in one page
const ROUTE = "/authed/$org/p/$projectId/s/$se/deployments/" as const;


export function DeploymentsPage() {
  const { org, projectId, se } = useParams({ from: ROUTE });
  const search = useSearch({ strict: false }) as { status?: string; trigger?: string; q?: string; branch?: string; author?: string; since?: string };
  const set = useSetSearch();
  const role = useRole(org);
  const developer = atLeast(role, "developer");
  const { selected, missing } = useSelectedServiceEnv(org, projectId, se);
  const [limit, setLimit] = useState(PAGE);
  const q = useDeployments(org, selected?.id, limit);
  const pushes = usePushes(org, projectId).data;
  const environments = useProject(org, projectId).data?.environments;
  const plan = useOrgPlan(org).data?.plan;
  const [creating, setCreating] = useState(false);
  const [retention, setRetention] = useState(false);

  const status = csv(search.status);
  const trigger = csv(search.trigger);
  const branchFilter = csv(search.branch);
  const authorFilter = csv(search.author);
  const since = String(search.since ?? "");
  const text = search.q ?? "";
  const all = q.data ?? [];
  const envBranch = environments?.find((e) => e.id === selected?.environment_id)?.branch;
  const branch = envBranch ?? "main";
  // Builds that are not deployments: still running, or ended without one. They show in the list like the rest.
  const pending = usePendingReleases(org, projectId, selected, envBranch, q.data);
  const [openBuild, setOpenBuild] = useState<string>();
  const opened = pending.find((r) => r.id === openBuild);
  const push = (d: Deployment) => (d.push_id ? pushes?.get(d.push_id) : undefined);
  const branchOf = (d: Deployment) => push(d)?.ref.replace("refs/heads/", "") ?? branch;
  const authorOf = (d: Deployment) => push(d)?.pusher;
  const facet = (of: (d: Deployment) => string | undefined): [string, number][] => {
    const n = new Map<string, number>();
    for (const d of all) {
      const v = of(d);
      if (v) n.set(v, (n.get(v) ?? 0) + 1);
    }
    return [...n].sort((a, b) => a[0].localeCompare(b[0]));
  };
  const { forDeployment, dialog } = useDeploymentActions(org, selected, all);
  // Where the service answers now; only the current deployment is behind it.
  const url = useDomains(org, selected?.id).data?.find((d) => d.verified && d.url && !d.redirect_to)?.url;
  const rows = all.filter((d) => {
    if (status.length && !status.includes(d.status)) return false;
    if (trigger.length && !trigger.includes(d.trigger)) return false;
    if (branchFilter.length && !branchFilter.includes(branchOf(d))) return false;
    if (authorFilter.length && !authorFilter.includes(authorOf(d) ?? "")) return false;
    if (since && Date.now() - Date.parse(d.created_at) > Number(since) * 86_400_000) return false;
    if (text) {
      const needle = text.toLowerCase();
      const msg = (d.push_id ? pushes?.get(d.push_id)?.message : undefined) ?? "";
      if (!d.sha.toLowerCase().includes(needle) && !msg.toLowerCase().includes(needle)) return false;
    }
    return true;
  });
  const PENDING_STATUS: Record<string, string> = { checking: "pending", queued: "pending", building: "in_progress", starting: "in_progress", failed: "failed", canceled: "canceled", refused: "failed" };
  const pendingRows = pending.filter((r) =>
    (!status.length || status.includes(PENDING_STATUS[r.state]!)) && (!trigger.length || trigger.includes(r.push.source === "manual" ? "manual" : "push")) &&
    (!branchFilter.length || branchFilter.includes(r.push.ref.replace("refs/heads/", ""))) && (!authorFilter.length || authorFilter.includes(r.push.pusher)) &&
    (!since || Date.now() - Date.parse(r.push.received_at) <= Number(since) * 86_400_000) &&
    (!text || `${r.push.after_sha} ${r.push.message}`.toLowerCase().includes(text.toLowerCase())));
  const list = [...rows.map((d) => ({ at: d.created_at, d })), ...pendingRows.map((r) => ({ at: r.push.received_at, r }))].sort((a, b) => b.at.localeCompare(a.at));
  const filtered = status.length > 0 || trigger.length > 0 || branchFilter.length > 0 || authorFilter.length > 0 || !!since || !!text;
  const onFilter = (p: FilterPatch) =>
    set({
      ...(p.status !== undefined && { status: toCsv(p.status) }),
      ...(p.trigger !== undefined && { trigger: toCsv(p.trigger) }),
      ...(p.branch !== undefined && { branch: toCsv(p.branch) }),
      ...(p.author !== undefined && { author: toCsv(p.author) }),
      ...(p.since !== undefined && { since: p.since || undefined }),
      ...(p.q !== undefined && { q: p.q || undefined }),
    });
  const clearAll = () => set({ status: undefined, trigger: undefined, branch: undefined, author: undefined, since: undefined, q: undefined });
  // There may be more when a full page came back.
  const more = all.length >= limit && limit < MAX_PAGE;

  if (missing) return <div className="mx-auto max-w-6xl p-6"><EmptyState icon={<Rocket />} title="Service not found">This service or environment no longer exists. Pick another from the switcher above.</EmptyState></div>;

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title="Deployments"
        actions={
          <Menu>
            <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="Deployment options"><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
            <MenuContent>
              {developer && <MenuItem onSelect={() => setCreating(true)}>Create Deployment <Rocket strokeWidth={1.5} /></MenuItem>}
              <MenuItem asChild><NavLink href={paths.projectEnvironments(org, projectId)}>Environment Settings</NavLink></MenuItem>
              <MenuItem onSelect={() => setRetention(true)}>Deployment Retention</MenuItem>
            </MenuContent>
          </Menu>
        }
      />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <FilterPopover rows={all} status={status} trigger={trigger} branch={branchFilter} author={authorFilter} since={since} q={text} branches={facet(branchOf)} authors={facet(authorOf)} onChange={onFilter} />
        {selected && <FilterPill label="Environment" value={selected.environment_name} />}
        {status.length > 0 && <FilterPill label="Status" value={status.map((s) => STATUS_FACETS.find((f) => f.value === s)?.label ?? s).join(", ")} onClear={() => set({ status: undefined })} />}
        {trigger.length > 0 && <FilterPill label="Trigger" value={trigger.map((t) => TRIGGER_FACETS.find((f) => f.value === t)?.label ?? t).join(", ")} onClear={() => set({ trigger: undefined })} />}
        {branchFilter.length > 0 && <FilterPill label="Branch" value={branchFilter.join(", ")} onClear={() => set({ branch: undefined })} />}
        {authorFilter.length > 0 && <FilterPill label="Author" value={authorFilter.join(", ")} onClear={() => set({ author: undefined })} />}
        {since && <FilterPill label="Date" value={SINCE_OPTIONS.find((o) => o.value === since)?.label ?? since} onClear={() => set({ since: undefined })} />}
        {text && <FilterPill label="Commit" value={text} onClear={() => set({ q: undefined })} />}
      </div>

      <div className="overflow-hidden rounded-md bg-surface shadow-card">
        {q.isLoadingError ? <LoadErrorCard query={q} what="deployments" /> : q.isLoading || !selected ? (
          [0, 1, 2, 3, 4].map((i) => <div key={i} className="flex h-12 items-center gap-6 border-b border-line px-3 last:border-0"><Skeleton className="h-4 w-56" /><Skeleton className="h-4 w-24" /><Skeleton className="h-6 w-24 rounded-full" /><Skeleton className="ml-auto h-4 w-20" /></div>)
        ) : list.length === 0 ? (
          <EmptyState icon={<Rocket />} title={filtered ? "No deployments match" : "No deployments"} action={filtered ? <Button onClick={clearAll}>Clear filters</Button> : undefined}>
            {filtered ? "No deployment matches these filters." : "Push to a deploy branch to create the first one."}
          </EmptyState>
        ) : (
          list.map((x) => {
            if ("r" in x) return <PendingRow key={x.r.id} r={x.r} env={selected.environment_name} onOpen={() => setOpenBuild(x.r.id)} />;
            const { d } = x;
            const isCurrent = d.id === selected.current_deployment_id;
            return (
              <Row key={d.id} d={d} href={paths.deployment(org, projectId, se, d.id)} current={isCurrent} env={selected.environment_name} branch={branchOf(d)} url={isCurrent ? url : undefined}
                message={d.push_id ? pushes?.get(d.push_id)?.message : undefined} pusher={d.push_id ? pushes?.get(d.push_id)?.pusher : undefined}
                actions={forDeployment(d)} />
            );
          })
        )}
      </div>
      {more && <div className="mt-4 flex justify-center"><Button variant="secondary" disabled={q.isFetching} onClick={() => setLimit((l) => Math.min(MAX_PAGE, l + PAGE))}>{q.isFetching ? "Loading…" : "Load more"}</Button></div>}
      <p className="mt-4 text-muted">Deployments are kept as long as your plan's retention allows. Older ones are removed.</p>

      {opened && <BuildSheet org={org} r={opened} developer={developer} onClose={() => setOpenBuild(undefined)} />}
      {creating && <DeploySheet org={org} initial={{ projectId, se }} onClose={() => setCreating(false)} />}
      <InfoDialog open={retention} onOpenChange={setRetention} title="Deployment Retention">
        {plan ? <>Deployment history is kept for <span className="font-medium text-fg">{plan.limits.event_retention_days < 0 ? "as long as the organization exists" : `${plan.limits.event_retention_days} days`}</span> on the {plan.name} plan. Older deployments are removed, along with their activity.</> : "Loading your plan…"}
      </InfoDialog>
      {dialog}
    </div>
  );
}

function Row({ d, href, current, branch, env, message, pusher, actions, url }: { d: Deployment; href: string; current: boolean; branch: string; env: string; message?: string; pusher?: string; actions: DeploymentActions; url?: string }) {
  const s = deploymentStatus(d);
  const dur = durationBetween(d.started_at, d.finished_at);
  return (
    <div className="group relative flex h-12 items-center gap-6 border-b border-line px-3 last:border-0 hover:bg-hover/50">
      <NavLink href={href} className="absolute inset-0" aria-label={`Open deployment ${d.id}`} />
      <div className="min-w-0 flex-1 truncate font-medium">{message ?? triggerLabel(d.trigger)}</div>
      <div className="flex w-40 shrink-0 items-center gap-2"><StatusDot {...s} className="text-fg" /><span className="num text-muted">{dur}</span></div>
      <div className="hidden w-28 shrink-0 md:block"><Pill solid={current} className="capitalize">{env}</Pill></div>
      <div className="hidden w-24 shrink-0 items-center md:flex"><Sha sha={d.sha} /></div>
      <div className="hidden w-20 shrink-0 items-center lg:flex"><Branch name={branch} /></div>
      <div className="flex w-28 shrink-0 items-center justify-end gap-2 whitespace-nowrap text-muted"><span>{when(d.created_at)}</span><span className="flex size-5 shrink-0">{pusher && <Avatar name={pusher} size={20} />}</span></div>
      <RowMenu d={d} actions={actions} href={href} url={url} />
    </div>
  );
}

function RowMenu({ d, href, actions, url }: { d: Deployment; href: string; actions: DeploymentActions; url?: string }) {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const project = useProject(org, projectId).data?.project;
  const hasActions = actions.redeploy || actions.switchTo || actions.cancel;
  return (
    <Menu>
      <MenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label={`Actions for deployment ${d.id}`} className="relative"><Ellipsis strokeWidth={1.5} /></Button>
      </MenuTrigger>
      <MenuContent>
        {actions.switchTo && <MenuItem onSelect={actions.switchTo.run}>{actions.switchTo.label}</MenuItem>}
        {actions.redeploy && <MenuItem onSelect={actions.redeploy}>Redeploy</MenuItem>}
        {actions.cancel && <MenuItem className="text-red" onSelect={actions.cancel}>Cancel Deployment</MenuItem>}
        {hasActions && <MenuSeparator />}
        <MenuItem asChild><NavLink href={href}>Inspect Deployment</NavLink></MenuItem>
        {url && <MenuItem asChild><a href={url} target="_blank" rel="noreferrer">Visit <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
        {url && <MenuItem onSelect={() => void copyToast(url, "Copied the URL")}>Copy URL <Copy strokeWidth={1.5} /></MenuItem>}
        {project && <MenuItem asChild><a href={`https://github.com/${project.full_name}/commit/${d.sha}`} target="_blank" rel="noreferrer">View Source <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
        <MenuItem onSelect={() => void copyToast(d.sha, "Copied the commit SHA")}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
      </MenuContent>
    </Menu>
  );
}
