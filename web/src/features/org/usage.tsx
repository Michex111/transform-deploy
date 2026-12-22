import { UsageOverTime } from "./usage-history";
import { LoadErrorCard } from "@/components/app/load-error";
import { useParams } from "@tanstack/react-router";
import { useOrgPlan, useOrgUsage, usePlans } from "@/api/org";
import type { Plan } from "@/api/types";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Card } from "@/components/ui/card";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { binarySize } from "@/lib/format";

const LIMITS: { key: keyof Plan["limits"]; label: string; fmt?: (v: never) => string }[] = [
  { key: "max_services", label: "Services" },
  { key: "max_instances", label: "Instances" },
  { key: "max_domains", label: "Domains" },
  { key: "disk_max_gb", label: "Disk per service", fmt: ((v: number) => `${v} GB`) as never },
  { key: "concurrent_builds", label: "Concurrent builds" },
  { key: "builds_per_day", label: "Builds per day" },
  { key: "edge_requests_per_sec", label: "Edge requests / second" },
  { key: "log_retention_days", label: "Log retention", fmt: ((v: number) => `${v} days`) as never },
  { key: "metrics_retention_days", label: "Metrics retention", fmt: ((v: number) => `${v} days`) as never },
  { key: "event_retention_days", label: "Activity retention", fmt: ((v: number) => `${v} days`) as never },
];
const show = (l: (typeof LIMITS)[number], p: Plan) => (l.fmt ? (l.fmt as (v: unknown) => string)(p.limits[l.key]) : String(p.limits[l.key]));

export function UsagePage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const state = useOrgPlan(org);
  const plans = usePlans();
  const usage = useOrgUsage(org);
  const plan = state.data?.plan;
  const u = usage.data;
  // Limits that have a meter when the control plane reports usage; the rest are shown as plain values.
  const METERED: (keyof Plan["limits"])[] = ["max_services", "max_instances", "max_domains", "builds_per_day", "concurrent_builds", "disk_max_gb"];
  const plain = u ? LIMITS.filter((l) => !METERED.includes(l.key)) : LIMITS;

  const compare: Column<(typeof LIMITS)[number]>[] = [
    { id: "limit", header: "Limit", cell: (l) => l.label },
    ...(plans.data ?? []).map((p): Column<(typeof LIMITS)[number]> => ({ id: p.id, header: p.name + (p.id === plan?.id ? " (current)" : ""), cell: (l) => <span className={p.id === plan?.id ? "font-medium" : "text-muted"}>{show(l, p)}</span> })),
    { id: "shell", header: "", className: "hidden" , cell: () => null },
  ];

  return (
    <div className="mx-auto max-w-5xl space-y-6 p-6">
      <PageHeader title="Usage" description="Your plan and what it allows." />
      {state.isLoadingError ? <LoadErrorCard query={state} what="your plan" /> : state.isLoading || !plan ? <Skeleton className="h-48" /> : (
        <Card className="p-5">
          <div className="flex items-center gap-3"><h2 className="text-xl font-semibold tracking-[-0.4px]">{plan.name}</h2><Pill solid>Current plan</Pill></div>
          {usage.isLoading && <Skeleton className="mt-5 h-24" />}
          {u && plan && (
            <div className="mt-5 grid gap-x-8 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
              <Meter label="Services" used={u.services} cap={plan.limits.max_services} />
              <Meter label="Instances" used={u.instances} cap={plan.limits.max_instances} />
              <Meter label="Custom domains" used={u.domains} cap={plan.limits.max_domains} />
              <Meter label="Builds today" used={u.builds_today} cap={plan.limits.builds_per_day} hint="Over the last 24 hours" />
              <Meter label="Running builds" used={u.concurrent_builds} cap={plan.limits.concurrent_builds} />
              <Meter label="Largest disk" used={u.largest_disk_bytes} cap={plan.limits.disk_max_gb < 0 ? -1 : plan.limits.disk_max_gb * 2 ** 30} format={binarySize} hint="The plan caps each disk, not the total" />
            </div>
          )}
          {usage.isError && <p className="mt-4 text-muted">Current usage isn't available from this control plane yet, so only the limits are shown.</p>}
          <dl className="mt-5 grid gap-x-8 gap-y-4 border-t border-line pt-5 sm:grid-cols-2 lg:grid-cols-5">
            {plain.map((l) => (<div key={l.key}><dt className="text-muted">{l.label}</dt><dd className="num mt-0.5 text-lg font-medium">{show(l, plan)}</dd></div>))}
            <div><dt className="text-muted">Shell access</dt><dd className="mt-0.5 text-lg font-medium">{plan.limits.shell ? "Included" : "Not included"}</dd></div>
          </dl>
        </Card>
      )}
      <UsageOverTime org={org} />
      <section aria-labelledby="types">
        <h2 id="types" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Instance types</h2>
        <DataTable query={state} what="instance types" loading={state.isLoading} rows={state.data?.instance_types ?? []} getKey={(t) => t.id}
          columns={[{ id: "n", header: "Type", cell: (t) => <span className="font-medium">{t.name}</span> }, { id: "c", header: "vCPU", sort: (t) => t.cpu, cell: (t) => <span className="num">{t.cpu}</span> }, { id: "m", header: "Memory", sort: (t) => t.memory_bytes, cell: (t) => <span className="num">{binarySize(t.memory_bytes)}</span> }]} />
      </section>
      <section aria-labelledby="compare">
        <h2 id="compare" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Compare plans</h2>
        <DataTable query={plans} what="the plans" loading={plans.isLoading} rows={LIMITS} getKey={(l) => l.key} columns={compare.filter((c) => c.id !== "shell")} />
      </section>
    </div>
  );
}
