import { projectName } from "@/lib/project";
import { Bell, GitPullRequestArrow } from "lucide-react";
import { useAlerts } from "@/api/observability";
import { useOrgPlan, useOrgUsage } from "@/api/org";
import { NavLink } from "@/components/app/nav-link";
import { LoadError } from "@/components/app/load-error";
import { StatusDot } from "@/components/app/status-dot";
import { Card } from "@/components/ui/card";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { deploymentStatus } from "@/lib/status";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import type { ProjectSummary } from "./use-summaries";

function Panel({ title, href, linkText, children }: { title: string; href?: string; linkText?: string; children: React.ReactNode }) {
  return (
    <section aria-label={title}>
      <div className="mb-2 flex items-center justify-between gap-3">
        <h2 className="font-semibold tracking-[var(--tracking-ui)]">{title}</h2>
        {href && <NavLink href={href} className="text-[13px] text-muted hover:text-fg">{linkText}</NavLink>}
      </div>
      <Card className="overflow-hidden">{children}</Card>
    </section>
  );
}

function Usage({ org }: { org: string }) {
  const plan = useOrgPlan(org).data?.plan;
  const q = useOrgUsage(org);
  const u = q.data;
  return (
    <Panel title="Usage" href={paths.usage(org)} linkText="Details">
      <div className="grid gap-4 p-4">
        {q.isLoading || !plan ? (
          <Skeleton className="h-24" />
        ) : !u ? (
          <p className="text-muted">Current usage isn't available. Your plan is {plan.name}.</p>
        ) : (
          <>
            <Meter label="Services" used={u.services} cap={plan.limits.max_services} />
            <Meter label="Instances" used={u.instances} cap={plan.limits.max_instances} />
            <Meter label="Custom domains" used={u.domains} cap={plan.limits.max_domains} />
            <Meter label="Builds today" used={u.builds_today} cap={plan.limits.builds_per_day} />
          </>
        )}
      </div>
    </Panel>
  );
}

function Alerts({ org }: { org: string }) {
  const q = useAlerts(org);
  const href = paths.orgArea(org, "observability", "alerts");
  // Firing ones first.
  const rules = [...(q.data ?? [])].sort((a, b) => Number(b.state === "firing") - Number(a.state === "firing")).slice(0, 3);
  return (
    <Panel title="Alerts" href={href} linkText="View all">
      {q.isLoadingError ? (
        <LoadError query={q} what="alerts" className="py-6" />
      ) : q.isLoading ? (
        <div className="p-4"><Skeleton className="h-10" /></div>
      ) : rules.length === 0 ? (
        <div className="p-4 text-center text-muted">
          <Bell className="mx-auto mb-2 size-5" strokeWidth={1.5} aria-hidden />
          <p>Get told when errors or traffic spike.</p>
          <NavLink href={`${href}?new=1`} className="mt-2 inline-block text-blue-text hover:underline">Create alert</NavLink>
        </div>
      ) : (
        <ul>
          {rules.map((a) => (
            <li key={a.id} className="flex items-center gap-2 border-b border-line px-4 py-2.5 last:border-0">
              <span aria-hidden className={a.state === "firing" ? "size-2 rounded-full bg-red" : a.enabled ? "size-2 rounded-full bg-teal" : "size-2 rounded-full bg-active"} />
              <span className="min-w-0 flex-1 truncate">{a.name}</span>
              <span className="text-[13px] text-muted">{a.state === "firing" ? "Firing" : a.enabled ? "OK" : "Off"}</span>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function Previews({ org, summaries }: { org: string; summaries: ProjectSummary[] }) {
  const rows = summaries.flatMap((s) => s.previews.map((p) => ({ ...p, project: s.project }))).sort((a, b) => b.deployment.created_at.localeCompare(a.deployment.created_at)).slice(0, 4);
  return (
    <Panel title="Recent previews">
      {rows.length === 0 ? (
        <div className="p-4 text-center text-muted">
          <GitPullRequestArrow className="mx-auto mb-2 size-5" strokeWidth={1.5} aria-hidden />
          Deployments outside production appear here.
        </div>
      ) : (
        <ul>
          {rows.map((r) => (
            <li key={r.deployment.id} className="border-b border-line last:border-0">
              <NavLink href={paths.deployment(org, r.project.id, r.env.id, r.deployment.id)} className="block px-4 py-2.5 hover:bg-hover/50">
                <div className="truncate font-medium">{r.message ?? r.deployment.sha.slice(0, 7)}</div>
                <div className="flex items-center gap-2 text-[13px] text-muted">
                  <StatusDot {...deploymentStatus(r.deployment)} />
                  <span className="min-w-0 flex-1 truncate">{projectName(r.project)} · {serviceEnvLabel(r.env)}</span>
                  <span className="shrink-0">{when(r.deployment.created_at)}</span>
                </div>
              </NavLink>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

export function HomePanels({ org, summaries, className }: { org: string; summaries: ProjectSummary[]; className?: string }) {
  return (
    <div className={className}>
      <Usage org={org} />
      <Alerts org={org} />
      <Previews org={org} summaries={summaries} />
    </div>
  );
}
