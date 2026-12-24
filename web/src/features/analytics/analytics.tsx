import { LoadErrorCard } from "@/components/app/load-error";
import { useParams, useSearch } from "@tanstack/react-router";
import { BarChart3, Cookie, Gauge, Globe, MoreHorizontal, Radio, ShieldCheck, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { toast } from "sonner";
import { useAnalytics, useWebConfig, useWebToggle } from "@/api/web-stats";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { BarList } from "@/components/app/bar-list";
import { ChartCard } from "@/components/app/chart-card";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { UnderlineTabs } from "@/components/ui/tabs";
import { DIM_LABEL, KPIS, UTM_DIMENSIONS, KPI_LABEL, change, decodeFilters, demoAnalytics, encodeFilters, kpiText, type Analytics, type Dimension, type Filter, type Kpi } from "@/lib/analytics";
import { atLeast, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";

const flag = (cc: string) => (/^[A-Z]{2}$/.test(cc) ? String.fromCodePoint(...[...cc].map((c) => 127397 + c.charCodeAt(0))) : "");

/** A card of rows for one dimension, with tabs when it holds several (Pages · Routes · Hostnames). */
function DimCard({ title, dims, data, onFilter }: { title: string; dims: Dimension[]; data: Analytics; onFilter?: (f: Filter) => void }) {
  const [dim, setDim] = useState(dims[0]!);
  return (
    <Card role="region" aria-label={title}>
      <CardHeader className="h-auto flex-col items-stretch gap-0 px-4 pb-0 pt-3">
        {dims.length > 1 ? <UnderlineTabs label={`${title} by`} value={dim} onChange={setDim} tabs={dims.map((d) => ({ value: d, label: DIM_LABEL[d].replace(/^UTM /, "") }))} /> : <CardTitle className="pb-3">{DIM_LABEL[dim]}</CardTitle>}
      </CardHeader>
      <div className="px-1 pb-3 pt-2">
        <BarList
          valueLabel="Visitors"
          empty="No visitors yet"
          rows={data.rows[dim].map((r) => ({ key: r.key, label: r.key, value: r.visitors, icon: dim === "country" ? <span aria-hidden>{flag(r.key)}</span> : undefined }))}
          onSelect={onFilter ? (r) => onFilter({ dim, value: r.key }) : undefined}
        />
      </div>
    </Card>
  );
}

/** The numbers: three tabs (value and change), the chart of the chosen one, and the cards below. */
function Dashboard({ data, range, onFilter }: { data: Analytics; range: string; onFilter?: (f: Filter) => void }) {
  const [kpi, setKpi] = useState<Kpi>("visitors");
  const pct = kpi === "bounce_rate";
  return (
    <div>
      <div role="tablist" aria-label="Metric" className="grid gap-3 sm:grid-cols-3">
        {KPIS.map((k) => {
          const d = change(data.totals[k], data.previous[k]);
          // A lower bounce rate is the good direction.
          const good = d ? (k === "bounce_rate" ? !d.up : d.up) : true;
          return (
            <button key={k} role="tab" aria-selected={kpi === k} onClick={() => setKpi(k)} className={`rounded-md bg-surface p-4 text-left shadow-card ${kpi === k ? "shadow-[inset_0_-2px_0_var(--ds-fg),0_0_0_1px_var(--ds-alpha-400)]" : "hover:bg-hover/60"}`}>
              <div className="text-muted">{KPI_LABEL[k]}</div>
              <div className="mt-1 flex items-center gap-2">
                <span className="num text-2xl font-semibold tracking-[var(--tracking-title)]">{kpiText(k, data.totals[k])}</span>
                {d && <span className={`num rounded-full px-2 py-0.5 text-xs font-medium ${good ? "bg-teal/15 text-teal" : "bg-red/15 text-red"}`}>{d.text}</span>}
              </div>
            </button>
          );
        })}
      </div>
      <div className="mt-3">
        <ChartCard title={KPI_LABEL[kpi]} height={200} withDate startLabel={`${range} ago`} data={data.series.map((s) => ({ t: s.t, v: pct ? s[kpi] * 100 : s[kpi] }))} series={[{ key: "v", label: KPI_LABEL[kpi], color: "var(--ds-blue-700)", value: kpiText(kpi, data.totals[kpi]) }]} yFormat={(n) => (pct ? `${Math.round(n)}%` : kpiText("visitors", n))} />
      </div>
      <div className="mt-4 grid gap-4 md:grid-cols-2">
        <DimCard title="Pages" dims={["page", "route", "hostname"]} data={data} onFilter={onFilter} />
        <DimCard title="Referrers" dims={["referrer"]} data={data} onFilter={onFilter} />
        <DimCard title="Countries" dims={["country"]} data={data} onFilter={onFilter} />
        <DimCard title="Devices" dims={["device", "browser", "os"]} data={data} onFilter={onFilter} />
        <DimCard title="UTM Parameters" dims={[...UTM_DIMENSIONS]} data={data} onFilter={onFilter} />
      </div>
    </div>
  );
}

const FEATURES: { icon: ReactNode; title: string; text: string }[] = [
  { icon: <Radio strokeWidth={1.5} />, title: "Real-time insights", text: "Visitors and page views as they happen." },
  { icon: <ShieldCheck strokeWidth={1.5} />, title: "Privacy first", text: "No cookies. Visitors are counted, never followed." },
  { icon: <Globe strokeWidth={1.5} />, title: "First-party", text: "Counted at your own edge, so ad blockers do not hide it." },
  { icon: <Gauge strokeWidth={1.5} />, title: "Stays fast", text: "Nothing to load: there is no script on the page." },
  { icon: <Cookie strokeWidth={1.5} />, title: "No setup", text: "It reads the requests the edge already sees." },
  { icon: <BarChart3 strokeWidth={1.5} />, title: "Click to filter", text: "Pick a page, country or browser to narrow everything." },
];

export function useWeb() {
  const { org = "", se = "" } = useParams({ strict: false }) as { org?: string; se?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const role = useRole(org);
  const limits = usePlatformLimits(org).data?.limits;
  return { org, se, search, set, limits, canAdmin: atLeast(role, "admin"), gates: rangeGates(limits) };
}

export function AnalyticsPage() {
  const w = useWeb();
  const range = useUrlRange("7d");
  const cfg = useWebConfig("analytics", w.org, w.se);
  const toggle = useWebToggle("analytics", w.org, w.se);
  const [off, setOff] = useState(false);
  const enabled = !!cfg.data?.enabled;
  const filters = decodeFilters(typeof w.search.filter === "string" ? w.search.filter : undefined);
  const data = useAnalytics(w.org, w.se, range, filters, enabled);
  const setFilters = (fs: Filter[]) => w.set({ filter: encodeFilters(fs) });
  const addFilter = (f: Filter) => !filters.some((x) => x.dim === f.dim && x.value === f.value) && setFilters([...filters.filter((x) => x.dim !== f.dim), f]);
  const allowed = w.limits?.analytics ?? true;
  const enable = () => toggle.mutateAsync(true).then(() => toast.success("Web Analytics is on"), (e: Error) => toast.error(e.message));
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title="Analytics"
        actions={
          enabled && (
            <>
              <TimeRange {...range} gates={w.gates} />
              <Menu>
                <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More Web Analytics actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent><MenuItem disabled={!w.canAdmin} className="text-red" onSelect={() => setOff(true)}>Disable Web Analytics</MenuItem></MenuContent>
              </Menu>
            </>
          )
        }
      />
      {cfg.isLoadingError ? <LoadErrorCard query={cfg} what="Web Analytics" /> : cfg.isLoading ? (
        <Skeleton className="h-64" />
      ) : !enabled ? (
        <>
          <Card className="p-6">
            <h2 className="text-xl font-semibold tracking-[var(--tracking-ui)]">Web Analytics</h2>
            <p className="mt-2 max-w-xl text-muted">See who visits, from where, on what, and which pages they read, counted from the requests your edge already serves. Nothing to install.</p>
            {!allowed && <div className="mt-4"><UpsellBanner><b>Upgrade to Pro to enable Web Analytics.</b> <span className="text-muted">Your plan does not include it.</span></UpsellBanner></div>}
            <div className="mt-4"><Button variant="primary" disabled={!w.canAdmin || !allowed || toggle.isPending} onClick={() => void enable()}>Enable</Button></div>
            <ul className="mt-6 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {FEATURES.map((f) => (
                <li key={f.title} className="flex gap-3 rounded-md p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]"><span className="mt-0.5 text-muted [&_svg]:size-4">{f.icon}</span><span><span className="block font-medium">{f.title}</span><span className="text-muted">{f.text}</span></span></li>
              ))}
            </ul>
          </Card>
          <div className="relative mt-6">
            <Pill className="absolute right-3 top-3 z-10">Demo Data</Pill>
            <div aria-hidden inert className="pointer-events-none select-none opacity-40"><Dashboard data={demoAnalytics()} range="14d" /></div>
          </div>
        </>
      ) : (
        <>
          {filters.length > 0 && (
            <div className="mb-4 flex flex-wrap items-center gap-2" aria-label="Filters" role="group">
              {filters.map((f) => (
                <button key={`${f.dim}:${f.value}`} aria-label={`Remove filter ${DIM_LABEL[f.dim]}: ${f.value}`} onClick={() => setFilters(filters.filter((x) => x !== f))} className="inline-flex h-7 items-center gap-1.5 rounded-full bg-active px-3 text-[13px] hover:bg-hover">
                  <span className="text-muted">{DIM_LABEL[f.dim]}</span> {f.value} <X className="size-3.5 text-muted" strokeWidth={1.5} />
                </button>
              ))}
              <Button variant="ghost" size="sm" onClick={() => setFilters([])}>Clear all</Button>
            </div>
          )}
          {data.isLoadingError ? <LoadErrorCard query={data} what="analytics" /> : data.isLoading || !data.data ? <Skeleton className="h-96" /> : <Dashboard data={data.data} range={range.value} onFilter={addFilter} />}
        </>
      )}
      <ConfirmDialog open={off} onOpenChange={setOff} title="Disable Web Analytics?" description="Counting stops. What was counted so far stays, and shows again if you turn it back on." confirmLabel="Disable" tone="danger" onConfirm={() => toggle.mutateAsync(false).then(() => toast.success("Web Analytics is off"))} />
    </div>
  );
}
