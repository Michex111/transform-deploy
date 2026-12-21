import { useParams, useSearch } from "@tanstack/react-router";
import { Copy, Ellipsis, ExternalLink, Rocket } from "lucide-react";
import { useState } from "react";
import { useDeployments, useProject, usePushes } from "@/api/hooks";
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
import { deploymentStatus, TRIGGER_LABEL } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { useDeploymentActions, type DeploymentActions } from "./actions";
import { FilterPopover, STATUS_FACETS, TRIGGER_FACETS } from "./filter-popover";

const ROUTE = "/authed/$org/p/$projectId/s/$se/deployments/" as const;


export function DeploymentsPage() {
  const { org, projectId, se } = useParams({ from: ROUTE });
  const search = useSearch({ strict: false }) as { status?: string; trigger?: string; q?: string };
  const set = useSetSearch();
  const role = useRole(org);
  const developer = atLeast(role, "developer");
  const { selected, missing } = useSelectedServiceEnv(org, projectId, se);
  const q = useDeployments(org, selected?.id);
  const pushes = usePushes(org, projectId).data;
  const environments = useProject(org, projectId).data?.environments;
  const plan = useOrgPlan(org).data?.plan;
  const [creating, setCreating] = useState(false);
  const [retention, setRetention] = useState(false);

  const status = csv(search.status);
  const trigger = csv(search.trigger);
  const text = search.q ?? "";
  const all = q.data ?? [];
  const { forDeployment, dialog } = useDeploymentActions(org, selected, all);
  const rows = all.filter((d) => {
    if (status.length && !status.includes(d.status)) return false;
    if (trigger.length && !trigger.includes(d.trigger)) return false;
    if (text) {
      const needle = text.toLowerCase();
      const msg = (d.push_id ? pushes?.get(d.push_id)?.message : undefined) ?? "";
      if (!d.sha.toLowerCase().includes(needle) && !msg.toLowerCase().includes(needle)) return false;
    }
    return true;
  });
  const filtered = status.length > 0 || trigger.length > 0 || !!text;
  const onFilter = (p: { status?: string[]; trigger?: string[]; q?: string }) =>
    set({ ...(p.status !== undefined && { status: toCsv(p.status) }), ...(p.trigger !== undefined && { trigger: toCsv(p.trigger) }), ...(p.q !== undefined && { q: p.q || undefined }) });
  const clearAll = () => set({ status: undefined, trigger: undefined, q: undefined });

  if (missing) return <div className="mx-auto max-w-6xl p-6"><EmptyState icon={<Rocket />} title="Service not found">This service or environment no longer exists. Pick another from the switcher above.</EmptyState></div>;

  const branch = environments?.find((e) => e.id === selected?.environment_id)?.branch ?? "main";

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
        <FilterPopover rows={all} status={status} trigger={trigger} q={text} onChange={onFilter} />
        {selected && <FilterPill label="Environment" value={selected.environment_name} />}
        {status.length > 0 && <FilterPill label="Status" value={status.map((s) => STATUS_FACETS.find((f) => f.value === s)?.label ?? s).join(", ")} onClear={() => set({ status: undefined })} />}
        {trigger.length > 0 && <FilterPill label="Trigger" value={trigger.map((t) => TRIGGER_FACETS.find((f) => f.value === t)?.label ?? t).join(", ")} onClear={() => set({ trigger: undefined })} />}
        {text && <FilterPill label="Commit" value={text} onClear={() => set({ q: undefined })} />}
      </div>

      <div className="overflow-hidden rounded-md bg-surface shadow-card">
        {q.isLoading || !selected ? (
          [0, 1, 2, 3, 4].map((i) => <div key={i} className="flex h-12 items-center gap-6 border-b border-line px-3 last:border-0"><Skeleton className="h-4 w-56" /><Skeleton className="h-4 w-24" /><Skeleton className="h-6 w-24 rounded-full" /><Skeleton className="ml-auto h-4 w-20" /></div>)
        ) : rows.length === 0 ? (
          <EmptyState icon={<Rocket />} title={filtered ? "No deployments match" : "No deployments"} action={filtered ? <Button onClick={clearAll}>Clear filters</Button> : undefined}>
            {filtered ? "No deployment matches these filters." : "Push to a deploy branch to create the first one."}
          </EmptyState>
        ) : (
          rows.map((d) => {
            const isCurrent = d.id === selected.current_deployment_id;
            return (
              <Row key={d.id} d={d} href={paths.deployment(org, projectId, se, d.id)} current={isCurrent} env={selected.environment_name} branch={branch}
                message={d.push_id ? pushes?.get(d.push_id)?.message : undefined} pusher={d.push_id ? pushes?.get(d.push_id)?.pusher : undefined}
                actions={forDeployment(d)} />
            );
          })
        )}
      </div>
      <p className="mt-4 text-muted">Deployments are kept as long as your plan's retention allows. Older ones are removed.</p>

      {creating && <DeploySheet org={org} initial={{ projectId, se }} onClose={() => setCreating(false)} />}
      <InfoDialog open={retention} onOpenChange={setRetention} title="Deployment Retention">
        {plan ? <>Deployment history is kept for <span className="font-medium text-fg">{plan.limits.event_retention_days < 0 ? "as long as the organization exists" : `${plan.limits.event_retention_days} days`}</span> on the {plan.name} plan. Older deployments are removed, along with their activity.</> : "Loading your plan…"}
      </InfoDialog>
      {dialog}
    </div>
  );
}

function Row({ d, href, current, branch, env, message, pusher, actions }: { d: Deployment; href: string; current: boolean; branch: string; env: string; message?: string; pusher?: string; actions: DeploymentActions }) {
  const s = deploymentStatus(d);
  const dur = durationBetween(d.started_at, d.finished_at);
  return (
    <div className="group relative flex h-12 items-center gap-6 border-b border-line px-3 last:border-0 hover:bg-hover/50">
      <NavLink href={href} className="absolute inset-0" aria-label={`Open deployment ${d.id}`} />
      <div className="min-w-0 flex-1 truncate font-medium">{message ?? TRIGGER_LABEL[d.trigger]}</div>
      <div className="flex w-40 shrink-0 items-center gap-2"><StatusDot {...s} className="text-fg" /><span className="num text-muted">{dur}</span></div>
      <div className="hidden w-28 shrink-0 md:block"><Pill solid={current} className="capitalize">{env}</Pill></div>
      <div className="hidden w-24 shrink-0 md:block"><Sha sha={d.sha} /></div>
      <div className="hidden w-20 shrink-0 lg:block"><Branch name={branch} /></div>
      <div className="flex w-28 shrink-0 items-center justify-end gap-2 whitespace-nowrap text-muted"><span>{when(d.created_at)}</span><span className="size-5 shrink-0">{pusher && <Avatar name={pusher} size={20} />}</span></div>
      <RowMenu d={d} actions={actions} href={href} />
    </div>
  );
}

function RowMenu({ d, href, actions }: { d: Deployment; href: string; actions: DeploymentActions }) {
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
        {project && <MenuItem asChild><a href={`https://github.com/${project.full_name}/commit/${d.sha}`} target="_blank" rel="noreferrer">View Source <ExternalLink strokeWidth={1.5} /></a></MenuItem>}
        <MenuItem onSelect={() => void navigator.clipboard?.writeText(d.sha)}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
      </MenuContent>
    </Menu>
  );
}
