import { NoData } from "@/components/app/chart-card";
import { LoadErrorCard } from "@/components/app/load-error";
import { MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { Area, AreaChart, CartesianGrid, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { toast } from "sonner";
import { useInsights, useWebConfig, useWebToggle } from "@/api/web-stats";
import { BarList } from "@/components/app/bar-list";
import { CodeTabs } from "@/components/app/code-tabs";
import { PageHeader } from "@/components/app/page-header";
import { Steps } from "@/components/app/steps";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { UnderlineTabs } from "@/components/ui/tabs";
import { FRAMEWORKS, METRICS, METRIC_DEFS, METRIC_LABEL, NAV_TYPES, PERCENTILES, RATING_COLOR, RATING_LABEL, ratingOfScore, snippetFor, valueText, type Device, type Insights, type InsightsRow, type MetricId, type MetricSummary, type NavType, type Pct, type Rating } from "@/lib/insights";
import { useWeb } from "@/features/analytics/analytics";

const cap = (s: string) => s[0]!.toUpperCase() + s.slice(1);

/** The score as a ring with the number inside. */
function Ring({ score, size = 44, label }: { score: number; size?: number; label?: string }) {
  const r = (size - 6) / 2;
  const c = 2 * Math.PI * r;
  const color = RATING_COLOR[ratingOfScore(score)];
  return (
    <span role="img" aria-label={label ?? `Score ${score}`} className="relative inline-flex shrink-0 items-center justify-center" style={{ width: size, height: size }}>
      <svg width={size} height={size} aria-hidden className="-rotate-90">
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--ds-alpha-400)" strokeWidth={3} />
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke={color} strokeWidth={3} strokeLinecap="round" strokeDasharray={`${(c * score) / 100} ${c}`} />
      </svg>
      <span className="num absolute text-[13px] font-semibold" style={{ color }}>{score}</span>
    </span>
  );
}

/** Good, needs improvement and poor as three joined segments, as wide as the share of visits in each. */
function DistBar({ dist }: { dist: MetricSummary["dist"] }) {
  const seg = (r: Rating, v: number) => v > 0 && <span key={r} title={`${RATING_LABEL[r]} ${Math.round(v * 100)}%`} className="h-full" style={{ width: `${v * 100}%`, background: RATING_COLOR[r] }} />;
  return <span aria-hidden className="flex h-1.5 w-full gap-px overflow-hidden rounded-full bg-active">{seg("good", dist.good)}{seg("ni", dist.ni)}{seg("poor", dist.poor)}</span>;
}

function MetricCard({ m, active, onPick }: { m: MetricSummary; active: boolean; onPick: () => void }) {
  return (
    <button aria-pressed={active} aria-label={METRIC_LABEL[m.id]} onClick={onPick} className={`flex w-full flex-col gap-2 rounded-md bg-surface p-3 text-left shadow-card hover:bg-hover/60 ${active ? "shadow-[inset_3px_0_0_var(--ds-fg),0_0_0_1px_var(--ds-alpha-400)]" : ""}`}>
      <span className="flex items-center justify-between gap-2">
        <span>
          <span className="block text-[13px] text-muted">{METRIC_LABEL[m.id]}</span>
          <span className="num block text-xl font-semibold tracking-[var(--tracking-title)]">{valueText(m.id, m.value)}</span>
        </span>
        {m.id === "res" && <Ring score={m.score} />}
      </span>
      <DistBar dist={m.dist} />
    </button>
  );
}

/** The chosen metric over time with the lines where good and poor begin. Scores have thresholds at 90 and 50. */
function Trend({ d, metric }: { d: Insights; metric: MetricId }) {
  const lines = metric === "res" ? [{ v: 90, label: "Great" }, { v: 50, label: "Poor" }] : [{ v: METRIC_DEFS[metric].good, label: "Good" }, { v: METRIC_DEFS[metric].poor, label: "Poor" }];
  const data = d.series.map((s) => ({ t: s.t, value: s.value }));
  if (!data.some((p) => p.value != null)) return <NoData height="13rem" />;
  return (
    <div role="img" aria-label={`${METRIC_LABEL[metric]} over time at P${d.pct}`} className="h-52">
      <ResponsiveContainer width="100%" height="100%">
        <AreaChart data={data} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
          <CartesianGrid stroke="var(--ds-alpha-300)" vertical={false} />
          <XAxis dataKey="t" tickFormatter={(t: number) => new Date(t * 1000).toLocaleDateString("en", { month: "short", day: "numeric" })} stroke="var(--ds-gray-700)" tickLine={false} axisLine={false} minTickGap={40} />
          <YAxis width={44} stroke="var(--ds-gray-700)" tickLine={false} axisLine={false} tickFormatter={(v: number) => valueText(metric, v)} domain={metric === "res" ? [0, 100] : [0, "auto"]} />
          <Tooltip formatter={(v) => valueText(metric, Number(v))} labelFormatter={(t) => new Date(Number(t) * 1000).toLocaleString("en", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false })} />
          {lines.map((l) => <ReferenceLine key={l.label} y={l.v} stroke="var(--ds-gray-700)" strokeDasharray="4 4" label={{ value: l.label, position: "insideTopRight", fill: "var(--ds-gray-900)", fontSize: 11 }} />)}
          <Area type="monotone" dataKey="value" stroke="var(--ds-blue-700)" strokeWidth={1.5} fill="var(--ds-blue-700)" fillOpacity={0.12} connectNulls dot={false} isAnimationActive={false} />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  );
}

/** Routes or paths split by how well each does: Poor under 50, Needs Improvement 50 to 90, Great over 90. */
function Columns({ rows, metric }: { rows: InsightsRow[]; metric: MetricId }) {
  return (
    <div className="grid gap-4 md:grid-cols-3">
      {(["poor", "ni", "good"] as Rating[]).map((r) => {
        const mine = rows.filter((x) => ratingOfScore(x.score) === r);
        return (
          <section key={r} aria-label={`${RATING_LABEL[r]} ${r === "poor" ? "<50" : r === "ni" ? "50–90" : ">90"}`}>
            <h4 className="mb-1 flex items-center gap-2 px-3 text-[13px] font-medium"><span aria-hidden className="size-2 rounded-full" style={{ background: RATING_COLOR[r] }} />{RATING_LABEL[r]} <span className="text-muted">{r === "poor" ? "<50" : r === "ni" ? "50–90" : ">90"}</span></h4>
            <BarList rows={mine.slice(0, 8).map((x) => ({ key: x.key, label: <span className="font-mono">{x.key}</span>, value: x.samples, display: valueText(metric, x.value) }))} empty="None" />
          </section>
        );
      })}
    </div>
  );
}

function GetStarted({ org, se, canAdmin, allowed }: { org: string; se: string; canAdmin: boolean; allowed: boolean }) {
  const toggle = useWebToggle("insights", org, se);
  const [fw, setFw] = useState<string>("Next.js");
  return (
    <Card role="region" aria-label="Get Started">
      <CardHeader className="border-b border-line">
        <CardTitle>Get Started</CardTitle>
        <Select label="Framework" value={fw} onChange={setFw} options={FRAMEWORKS.map((f) => ({ value: f, label: f }))} className="w-44 justify-between" />
      </CardHeader>
      <div className="p-6">
        {!allowed && <div className="mb-4"><UpsellBanner><b>Upgrade to Pro to enable Speed Insights.</b> <span className="text-muted">Your plan does not include it.</span></UpsellBanner></div>}
        <Steps
          steps={[
            { title: "Add the script", description: "It is served by the edge, so there is nothing to install.", children: <CodeTabs label="Script" tabs={[{ label: fw, code: snippetFor(fw) }]} /> },
            { title: "Enable Speed Insights", description: "Reports are only kept while it is on.", children: <Button variant="primary" disabled={!canAdmin || !allowed || toggle.isPending} onClick={() => void toggle.mutateAsync(true).then(() => toast.success("Speed Insights is on"), (e: Error) => toast.error(e.message))}>Enable Speed Insights</Button> },
            { title: "Deploy & visit your site", description: "Numbers show up after a few visits. The first ones can take a minute." },
          ]}
        />
      </div>
    </Card>
  );
}

export function SpeedInsightsPage() {
  const w = useWeb();
  const range = useUrlRange("7d");
  const cfg = useWebConfig("insights", w.org, w.se);
  const toggle = useWebToggle("insights", w.org, w.se);
  const [off, setOff] = useState(false);
  const [tab, setTab] = useState<"routes" | "paths">("routes");
  const enabled = !!cfg.data?.enabled;
  const q = (k: string) => (typeof w.search[k] === "string" ? (w.search[k] as string) : undefined);
  const device: Device = q("device") === "mobile" ? "mobile" : "desktop";
  const metric = (METRICS as readonly string[]).includes(q("metric") ?? "") ? (q("metric") as MetricId) : "res";
  const pct = (PERCENTILES.find((p) => String(p) === q("pct")) ?? 75) as Pct;
  const nav = (NAV_TYPES as readonly string[]).includes(q("nav") ?? "") ? (q("nav") as NavType) : "all";
  const data = useInsights(w.org, w.se, range, { device, metric, pct, nav }, enabled);
  const d = data.data;
  const sel = d?.metrics.find((m) => m.id === metric);
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title="Speed Insights"
        actions={
          enabled && (
            <>
              <Segmented label="Device" value={device} onChange={(v) => w.set({ device: v === "desktop" ? undefined : v })} options={[{ value: "desktop", label: "Desktop" }, { value: "mobile", label: "Mobile" }]} />
              <TimeRange {...range} gates={w.gates} />
              <Menu>
                <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More Speed Insights actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent><MenuItem disabled={!w.canAdmin} className="text-red" onSelect={() => setOff(true)}>Disable Speed Insights</MenuItem></MenuContent>
              </Menu>
            </>
          )
        }
      />
      {cfg.isLoadingError ? <LoadErrorCard query={cfg} what="Speed Insights" /> : cfg.isLoading ? (
        <Skeleton className="h-64" />
      ) : !enabled ? (
        <GetStarted org={w.org} se={w.se} canAdmin={w.canAdmin} allowed={w.limits?.speed_insights ?? true} />
      ) : !d ? (
        <Skeleton className="h-96" />
      ) : d.samples === 0 ? (
        <Card className="p-8 text-center text-muted">No visits measured in this time range yet.</Card>
      ) : (
        <div className="grid gap-4 lg:grid-cols-[280px_1fr]">
          <div className="grid content-start gap-2" role="group" aria-label="Metrics">
            {d.metrics.map((m) => <MetricCard key={m.id} m={m} active={m.id === metric} onPick={() => w.set({ metric: m.id === "res" ? undefined : m.id })} />)}
          </div>
          <Card role="region" aria-label={METRIC_LABEL[metric]}>
            <CardHeader className="h-auto flex-wrap gap-3 py-3">
              <div>
                <div className="text-[13px] text-muted">{cap(device)}</div>
                <h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">{METRIC_LABEL[metric]}</h2>
              </div>
              <div className="flex items-center gap-3">
                <Segmented label="Navigation Type" value={nav} onChange={(v) => w.set({ nav: v === "all" ? undefined : v })} options={NAV_TYPES.map((n) => ({ value: n, label: cap(n) }))} />
                {sel && <Ring score={sel.score} size={48} label={`${METRIC_LABEL[metric]} score ${sel.score}`} />}
              </div>
            </CardHeader>
            <div className="px-4">
              <Segmented label="Percentile" value={String(pct) as `${Pct}`} onChange={(v) => w.set({ pct: v === "75" ? undefined : v })} options={PERCENTILES.map((p) => ({ value: String(p) as `${Pct}`, label: `P${p}` }))} />
              <div className="mt-3"><Trend d={d} metric={metric} /></div>
            </div>
            <div className="mt-4 px-4"><UnderlineTabs label="Break down by" value={tab} onChange={setTab} tabs={[{ value: "routes", label: "Routes" }, { value: "paths", label: "Paths" }]} /></div>
            <div className="px-1 py-4"><Columns rows={tab === "routes" ? d.routes : d.paths} metric={metric} /></div>
          </Card>
          <div className="lg:col-span-2">
            <Card role="region" aria-label="Countries">
              <CardHeader><CardTitle>Countries</CardTitle></CardHeader>
              <div className="px-1 pb-3">
                <BarList valueLabel={METRIC_LABEL[metric] === METRIC_LABEL.res ? "Score" : `${METRIC_DEFS[metric as Exclude<MetricId, "res">]?.short ?? ""} at P${pct}`} rows={d.countries.map((c) => ({ key: c.key, label: c.key, value: c.samples, display: `${valueText(metric, c.value)} · ${c.score}` }))} empty="No data" />
              </div>
            </Card>
          </div>
        </div>
      )}
      <ConfirmDialog open={off} onOpenChange={setOff} title="Disable Speed Insights?" description="New visits stop being measured. What was measured so far stays, and shows again if you turn it back on." confirmLabel="Disable" tone="danger" onConfirm={() => toggle.mutateAsync(false).then(() => toast.success("Speed Insights is off"))} />
    </div>
  );
}
