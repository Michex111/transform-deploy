import { useParams } from "@tanstack/react-router";
import { Copy, Ellipsis, Filter, Rocket } from "lucide-react";
import { useState } from "react";
import { useDeployments, useProject, usePushes } from "@/api/hooks";
import type { Deployment } from "@/api/types";
import { Branch, Sha } from "@/components/app/commit-ref";
import { EmptyState } from "@/components/app/empty-state";
import { FilterPill } from "@/components/app/filter-pill";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { durationBetween, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { deploymentStatus, TRIGGER_LABEL } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const ROUTE = "/authed/$org/p/$projectId/s/$se/deployments/" as const;
const STATUS_FILTERS: { value: Deployment["status"]; label: string }[] = [
  { value: "succeeded", label: "Ready" },
  { value: "in_progress", label: "Building" },
  { value: "failed", label: "Error" },
  { value: "canceled", label: "Canceled" },
  { value: "superseded", label: "Superseded" },
];

export function DeploymentsPage() {
  const { org, projectId, se } = useParams({ from: ROUTE });
  const { selected, missing } = useSelectedServiceEnv(org, projectId, se);
  const q = useDeployments(org, selected?.id);
  const pushes = usePushes(org, projectId).data;
  const environments = useProject(org, projectId).data?.environments;
  const [status, setStatus] = useState<Deployment["status"] | undefined>();
  const rows = (q.data ?? []).filter((d) => !status || d.status === status);

  if (missing) return <div className="mx-auto max-w-6xl p-6"><EmptyState icon={<Rocket />} title="Service not found">This service or environment no longer exists. Pick another from the switcher above.</EmptyState></div>;

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Deployments" />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Menu>
          <MenuTrigger asChild>
            <Button variant="secondary" className="rounded-full"><Filter strokeWidth={1.5} /> Add Filter</Button>
          </MenuTrigger>
          <MenuContent align="start">
            <MenuLabel>Status</MenuLabel>
            {STATUS_FILTERS.map((f) => (
              <MenuItem key={f.value} onSelect={() => setStatus(f.value)}>{f.label}</MenuItem>
            ))}
          </MenuContent>
        </Menu>
        {selected && <FilterPill label="Environment" value={selected.environment_name} />}
        {status && <FilterPill label="Status" value={STATUS_FILTERS.find((f) => f.value === status)!.label} onClear={() => setStatus(undefined)} />}
      </div>

      <div className="overflow-hidden rounded-md bg-surface shadow-card">
        {q.isLoading || !selected ? (
          [0, 1, 2, 3, 4].map((i) => <div key={i} className="flex h-12 items-center gap-6 border-b border-line px-3 last:border-0"><Skeleton className="h-4 w-56" /><Skeleton className="h-4 w-24" /><Skeleton className="h-6 w-24 rounded-full" /><Skeleton className="ml-auto h-4 w-20" /></div>)
        ) : rows.length === 0 ? (
          <EmptyState icon={<Rocket />} title="No deployments" action={status ? <Button onClick={() => setStatus(undefined)}>Clear filter</Button> : undefined}>
            {status ? "No deployment has this status." : "Push to a deploy branch to create the first one."}
          </EmptyState>
        ) : (
          rows.map((d) => <Row key={d.id} d={d} href={paths.deployment(org, projectId, se, d.id)} current={selected.current_deployment_id === d.id} env={selected.environment_name} message={d.push_id ? pushes?.get(d.push_id)?.message : undefined} branch={environments?.find((e) => e.id === selected.environment_id)?.branch ?? "main"} />)
        )}
      </div>
      <p className="mt-4 text-muted">Deployments are kept as long as your plan's retention allows. Older ones are removed.</p>
    </div>
  );
}

function Row({ d, href, current, branch, env, message }: { d: Deployment; href: string; current: boolean; branch: string; env: string; message?: string }) {
  const s = deploymentStatus(d);
  const dur = durationBetween(d.started_at, d.finished_at);
  return (
    <div className="group relative flex h-12 items-center gap-6 border-b border-line px-3 last:border-0 hover:bg-hover/50">
      <NavLink href={href} className="absolute inset-0" aria-label={`Open deployment ${d.id}`} />
      <div className="min-w-0 basis-64 truncate font-medium">{message ?? TRIGGER_LABEL[d.trigger]}</div>
      <div className="flex basis-40 items-center gap-2"><StatusDot {...s} className="text-fg" /><span className="num text-muted">{dur}</span></div>
      <div className="basis-28"><Pill solid={current} className="capitalize">{env}</Pill></div>
      <div className="basis-28"><Sha sha={d.sha} /></div>
      <div className="hidden basis-24 lg:block"><Branch name={branch} /></div>
      <div className="ml-auto flex items-center gap-2 text-muted"><span>{when(d.created_at)}</span></div>
      <Menu>
        <MenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label="Deployment actions" className="relative"><Ellipsis strokeWidth={1.5} /></Button>
        </MenuTrigger>
        <MenuContent>
          <MenuItem asChild>
            <NavLink href={href}>Inspect Deployment</NavLink>
          </MenuItem>
          <MenuItem onSelect={() => void navigator.clipboard?.writeText(d.sha)}>Copy commit SHA <Copy strokeWidth={1.5} /></MenuItem>
        </MenuContent>
      </Menu>
    </div>
  );
}
