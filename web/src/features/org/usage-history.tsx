import { useParams, useSearch } from "@tanstack/react-router";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { useProjects } from "@/api/hooks";
import { useUsageHistory } from "@/api/security";
import { ChartCard } from "@/components/app/chart-card";
import { LoadError } from "@/components/app/load-error";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Sparkline } from "@/components/app/sparkline";
import { Card } from "@/components/ui/card";
import { DataTable } from "@/components/ui/data-table";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { paths } from "@/lib/paths";
import { projectName } from "@/lib/project";
import { useSetSearch } from "@/lib/search";
import { daily, PRODUCTS, total, type Product, type UsageRow } from "@/lib/usage";

const RANGES = [{ value: "7", label: "Last 7 days" }, { value: "30", label: "Last 30 days" }, { value: "90", label: "Last 90 days" }];

function useRange() {
  const { days } = useSearch({ strict: false }) as { days?: string };
  const set = useSetSearch();
  const value = RANGES.some((r) => r.value === String(days)) ? String(days) : "30";
  return { days: Number(value), picker: <Select label="Date range" value={value} onChange={(v) => set({ days: v === "30" ? undefined : v })} options={RANGES} /> };
}

/** What each project used of each product, newest range first. */
function ByProject({ org, rows, product }: { org: string; rows: UsageRow[]; product?: Product }) {
  const projects = useProjects(org).data ?? [];
  const ids = [...new Set(rows.map((r) => r.project_id))];
  const shown = product ? [product] : PRODUCTS.filter((p) => ["requests", "transfer-out", "build-minutes", "instance-hours"].includes(p.id));
  return (
    <DataTable<string>
      rows={ids}
      getKey={(id) => id}
      empty={<p className="p-6 text-center text-muted">No project used anything in this range.</p>}
      columns={[
        { id: "project", header: "Project", cell: (id) => { const p = projects.find((x) => x.id === id); return p ? <NavLink href={paths.project(org, id)} className="font-medium hover:underline">{projectName(p)}</NavLink> : <span className="text-muted">Deleted project</span>; } },
        ...shown.map((p) => ({ id: p.id, header: p.label, sort: (id: string) => total(rows.filter((r) => r.project_id === id), p), cell: (id: string) => <span className="num">{p.format(total(rows.filter((r) => r.project_id === id), p))}</span> })),
      ]}
    />
  );
}

/** The usage-over-time part of the Usage page: a line per product, then the same by project. */
export function UsageOverTime({ org }: { org: string }) {
  const range = useRange();
  const q = useUsageHistory(org, range.days);
  const rows = q.data ?? [];
  return (
    <section aria-label="Usage over time" className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-xl font-semibold tracking-[-0.4px]">Usage over time</h2>
        {range.picker}
      </div>
      <Card className="overflow-hidden">
        {q.isLoadingError ? <LoadError query={q} what="usage" /> : q.isLoading ? <Skeleton className="m-4 h-40" /> : (
          <ul aria-label="Products">
            {PRODUCTS.map((p) => (
              <li key={p.id} className="border-b border-line last:border-0">
                <NavLink href={`${paths.usage(org)}/${p.id}${range.days === 30 ? "" : `?days=${range.days}`}`} className="flex h-14 items-center gap-4 px-4 hover:bg-hover/50">
                  <span className="min-w-0 flex-1 truncate font-medium">{p.label}</span>
                  <span aria-hidden className="hidden h-8 w-32 sm:block"><Sparkline data={daily(rows, p, range.days)} dataKey="v" /></span>
                  <span className="num w-28 shrink-0 text-right">{p.format(total(rows, p))}</span>
                  <ChevronRight className="size-4 shrink-0 text-muted" strokeWidth={1.5} aria-hidden />
                </NavLink>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {!q.isLoading && !q.isLoadingError && <ByProject org={org} rows={rows} />}
      <p className="text-muted">Days are UTC. Instance hours and memory are counted once each hour has ended.</p>
    </section>
  );
}

/** One product: its daily chart, then which projects it went to. */
export function UsageProductPage() {
  const { org = "", product = "" } = useParams({ strict: false }) as { org?: string; product?: string };
  const p = PRODUCTS.find((x) => x.id === product);
  const range = useRange();
  const q = useUsageHistory(org, range.days);
  const rows = q.data ?? [];
  const back = <NavLink href={paths.usage(org)} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-fg"><ChevronLeft className="size-4" strokeWidth={1.5} /> Usage</NavLink>;
  if (!p) return <div className="mx-auto max-w-5xl p-6">{back}<PageHeader title="Usage" description="There is no such product." /></div>;
  const data = daily(rows, p, range.days);
  return (
    <div className="mx-auto max-w-5xl space-y-4 p-6">
      <div>{back}<PageHeader title={p.label} actions={range.picker} /></div>
      {q.isLoadingError ? <Card><LoadError query={q} what="usage" /></Card> : q.isLoading ? <Skeleton className="h-80" /> : (
        <>
          <ChartCard title="Per day" height={260} data={data} startLabel={`${range.days} days ago`} endLabel="Today" withDate yFormat={(n) => p.format(n)} series={[{ key: "v", label: p.label, color: "var(--ds-blue-700)", value: p.format(total(rows, p)) }]} />
          <h2 className="font-semibold">By project</h2>
          <ByProject org={org} rows={rows} product={p} />
        </>
      )}
    </div>
  );
}
