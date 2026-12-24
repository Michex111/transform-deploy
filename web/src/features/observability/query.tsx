import { toastError } from "@/lib/toast-error";
import { Download, LineChart, Lock, Plus, Table2, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { useNotebookMutations, useNotebooks, useObsQuery, useObsSummary } from "@/api/observability";
import { ChartCard } from "@/components/app/chart-card";
import { ConditionBuilder } from "@/components/app/condition-builder";
import { PageHeader } from "@/components/app/page-header";
import { ResourceTable } from "@/components/app/resource-table";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { CopyButton } from "@/components/ui/copy-button";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { number } from "@/lib/format";
import { csv, toCsv } from "@/lib/search";
import { AGG_LABELS, DEFAULT_QUERY, DIMENSIONS, QUERY_METRICS, dimensionOf, filterToText, metricOf, parseFilter, resultChart, resultCsv, type QueryResult, type QuerySpec } from "@/lib/observability";
import { ObsToolbar, axisOf, useObsScope } from "./shared";

const fmtValue = (metric: string, n: number) => (metricOf(metric).unit === "bytes" ? number(n, "bytes") : metricOf(metric).unit === "ms" ? `${Math.round(n)}ms` : number(n));

/** The query the URL describes (the page is a function of its search params, so a link shares the query). */
export function useQuerySpec(): [QuerySpec, (p: Partial<QuerySpec>) => void] {
  const s = useObsScope();
  const m = QUERY_METRICS.find((x) => x.id === s.search.metric) ?? metricOf(DEFAULT_QUERY.metric);
  const agg = m.aggs.includes(String(s.search.agg)) ? String(s.search.agg) : m.aggs[0]!;
  const by = s.search.by === undefined ? DEFAULT_QUERY.by : csv(String(s.search.by)).filter((d) => dimensionOf(d)).slice(0, 3);
  const f = parseFilter(typeof s.search.f === "string" ? s.search.f : "");
  const spec: QuerySpec = { metric: m.id, agg, by, filter: "groups" in f ? f.groups : [], service_env: s.se, env: s.env };
  const set = (p: Partial<QuerySpec>) => {
    const next = { ...spec, ...p };
    const nm = metricOf(next.metric);
    if (!nm.aggs.includes(next.agg)) next.agg = nm.aggs[0]!;
    s.set({ metric: next.metric === DEFAULT_QUERY.metric ? undefined : next.metric, agg: next.agg === metricOf(next.metric).aggs[0] ? undefined : next.agg, by: next.by.length === 1 && next.by[0] === "service" ? undefined : (toCsv(next.by) ?? ""), f: filterToText(next.filter) || undefined });
  };
  return [spec, set];
}

/**
 * A filter typed as text (`status:500 route:/v1/orders OR status:429`). What is wrong with it shows under the box as you
 * type; the query changes on Enter or when the box loses focus, so a half-typed filter never runs.
 */
function FilterText({ spec, onChange, disabled }: { spec: QuerySpec; onChange: (g: QuerySpec["filter"]) => void; disabled?: boolean }) {
  const current = filterToText(spec.filter);
  const [text, setText] = useState(current);
  // The URL changed from outside (a link, the builder): show it, unless the box already says the same thing.
  useEffect(() => {
    const p = parseFilter(text);
    if (!("groups" in p) || filterToText(p.groups) !== current) setText(current);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only an outside change of the filter should rewrite the box
  }, [current]);
  const parsed = useMemo(() => parseFilter(text), [text]);
  const commit = () => {
    if ("groups" in parsed && filterToText(parsed.groups) !== current) onChange(parsed.groups);
  };
  return (
    <div>
      <Input aria-label="Filter" disabled={disabled} placeholder="status:500 route:/v1/orders OR status:429" className="font-mono" value={text} onChange={(e) => setText(e.target.value)} onBlur={commit} onKeyDown={(e) => e.key === "Enter" && commit()} />
      {"error" in parsed && <p role="alert" className="mt-1 text-[13px] text-red">{parsed.error}</p>}
    </div>
  );
}

function ByPills({ by, onChange, disabled }: { by: string[]; onChange: (b: string[]) => void; disabled?: boolean }) {
  const free = DIMENSIONS.filter((d) => !by.includes(d.id));
  return (
    <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Break down by">
      <span className="text-muted">by</span>
      {by.map((d) => (
        <span key={d} className="inline-flex h-7 items-center gap-1 rounded-md bg-active pl-2 pr-1 text-[13px] font-medium">
          {dimensionOf(d)?.label ?? d}
          <button aria-label={`Remove ${dimensionOf(d)?.label ?? d}`} disabled={disabled} onClick={() => onChange(by.filter((x) => x !== d))} className="flex size-5 items-center justify-center rounded text-muted hover:text-fg"><X className="size-3" strokeWidth={1.5} /></button>
        </span>
      ))}
      {by.length < 3 && (
        <Menu>
          <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="Add breakdown" disabled={disabled}><Plus strokeWidth={1.5} /></Button></MenuTrigger>
          <MenuContent align="start" className="max-h-80 overflow-auto">{free.map((d) => <MenuItem key={d.id} onSelect={() => onChange([...by, d.id])}>{d.label}</MenuItem>)}</MenuContent>
        </Menu>
      )}
    </div>
  );
}

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/csv" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function AddToNotebook({ spec, disabled }: { spec: QuerySpec; disabled: boolean }) {
  const s = useObsScope();
  const books = useNotebooks(s.org).data ?? [];
  const m = useNotebookMutations(s.org);
  const cell = (n: number) => ({ id: `c-${Date.now()}-${n}`, title: `${AGG_LABELS[spec.agg] ?? spec.agg} of ${metricOf(spec.metric).label}`, query: { ...spec, service_env: undefined } });
  const done = (name: string) => toast.success(`Added to ${name}`);
  return (
    <Menu>
      <MenuTrigger asChild><Button variant="secondary" disabled={disabled}>Add to Notebook</Button></MenuTrigger>
      <MenuContent>
        {books.map((n) => <MenuItem key={n.id} onSelect={() => m.update.mutate({ id: n.id, cells: [...n.cells, cell(n.cells.length)] }, { onSuccess: () => done(n.name), onError: toastError })}>{n.name}</MenuItem>)}
        {books.length > 0 && <MenuSeparator />}
        <MenuItem onSelect={() => m.create.mutate({ name: "Untitled notebook", cells: [cell(0)] }, { onSuccess: (n) => done(n.name), onError: (e) => toast.error(e.message) })}>New notebook <Plus strokeWidth={1.5} /></MenuItem>
      </MenuContent>
    </Menu>
  );
}

type View = "line" | "table";
/** The results of one query: a chart, and a table of what the chart is made of. Used by the page, and by each cell of a notebook. */
export function QueryResultView({ r, view, loading, unitMetric }: { r?: QueryResult; view: View; loading: boolean; unitMetric: string }) {
  const s = useObsScope();
  const ax = axisOf(s);
  const chart = useMemo(() => (r ? resultChart(r) : undefined), [r]);
  const dims = r?.by ?? [];
  return (
    <div className="grid gap-4">
      {view === "line" && chart && !loading && (
        <ChartCard title={`${AGG_LABELS[r!.agg] ?? r!.agg} of ${metricOf(r!.metric).label}`} data={chart.data} series={chart.series.map((x) => ({ key: x.key, label: x.label, color: x.color, value: fmtValue(unitMetric, x.total) }))} yFormat={(n) => fmtValue(unitMetric, n)} legend expandable {...ax} />
      )}
      <ResourceTable
        rows={r?.rows ?? []}
        getKey={(row) => JSON.stringify(row.key)}
        loading={loading}
        search={{ placeholder: "Search results…", text: (row) => Object.values(row.key).join(" ") }}
        empty={<p className="p-6 text-center text-muted">No data for this query in this time range.</p>}
        columns={[
          ...dims.map((d) => ({ id: d, header: dimensionOf(d)?.label ?? d, cell: (row: QueryResult["rows"][number]) => <span className="font-mono">{row.key[d] || "—"}</span>, sort: (row: QueryResult["rows"][number]) => row.key[d] ?? "" })),
          { id: "value", header: r ? `${metricOf(r.metric).label} (${AGG_LABELS[r.agg] ?? r.agg})` : "Value", cell: (row: QueryResult["rows"][number]) => <span className="num">{fmtValue(unitMetric, row.total)}</span>, sort: (row: QueryResult["rows"][number]) => row.total },
        ]}
      />
    </div>
  );
}

export function QueryPage() {
  const s = useObsScope();
  const [spec, set] = useQuerySpec();
  const [mode, setMode] = useState<"text" | "builder">("text");
  const view: View = s.search.view === "table" ? "table" : "line";
  const locked = !!s.limits && !s.limits.observability_plus;
  const q = useObsQuery(s.org, spec, s.range);
  const envs = useObsSummary(s.org, { range: s.range, group: "service", limit: 1 }).data?.environments;
  const m = metricOf(spec.metric);
  const gran = q.data ? (q.data.step >= 3600 ? `${q.data.step / 3600} hours` : `${Math.round(q.data.step / 60)} minutes`) : "…";
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Query" description="Chart any metric, broken down and filtered however you like." />
      {locked && (
        <div role="note" className="mb-4 flex items-center gap-2 rounded-md bg-surface px-4 py-3 shadow-card"><Lock className="size-4 text-muted" strokeWidth={1.5} /><span><b>Custom queries</b> are part of Observability Plus. This one is read-only.</span></div>
      )}
      <Card className="mb-4 grid gap-4 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Select label="Metric" value={spec.metric} onChange={(v) => set({ metric: v })} options={QUERY_METRICS.map((x) => ({ value: x.id, label: x.label }))} className="min-w-52 justify-between" />
          {m.aggs.length > 1 ? <Select label="Aggregation" value={spec.agg} onChange={(v) => set({ agg: v })} options={m.aggs.map((a) => ({ value: a, label: AGG_LABELS[a] ?? a }))} className="min-w-28 justify-between" /> : <span className="inline-flex h-9 items-center rounded-md bg-active px-3 text-muted">{AGG_LABELS[spec.agg] ?? spec.agg}</span>}
          <ByPills by={spec.by} onChange={(by) => set({ by })} disabled={locked} />
        </div>
        <div>
          <div className="mb-2 flex items-center justify-between">
            <span className="font-medium">Filter</span>
            <Segmented label="Filter mode" value={mode} onChange={setMode} options={[{ value: "text", label: "Text" }, { value: "builder", label: "Builder" }]} />
          </div>
          {mode === "text" ? <FilterText spec={spec} onChange={(filter) => set({ filter })} disabled={locked} /> : <ConditionBuilder attrs={DIMENSIONS} groups={spec.filter} onChange={(filter) => set({ filter })} />}
        </div>
      </Card>
      <ObsToolbar
        s={s}
        envs={envs}
        extra={
          <>
            <span className="inline-flex h-9 items-center gap-1.5 rounded-md px-2 text-muted">◷ {gran}</span>
            <Segmented label="View" iconOnly value={view} onChange={(v) => s.set({ view: v === "line" ? undefined : v })} options={[{ value: "line", label: "Chart", icon: <LineChart strokeWidth={1.5} /> }, { value: "table", label: "Table", icon: <Table2 strokeWidth={1.5} /> }]} />
          </>
        }
      />
      {q.isError ? <p role="alert" className="text-red">{q.error.message}</p> : <QueryResultView r={q.data} view={view} loading={q.isLoading} unitMetric={spec.metric} />}
      <div className="mt-4 flex items-center justify-end gap-2">
        <CopyButton label="Copy as CSV" value={q.data ? resultCsv(q.data) : ""} />
        <Button variant="secondary" disabled={!q.data} onClick={() => q.data && download(`${spec.metric}.csv`, resultCsv(q.data))}><Download strokeWidth={1.5} /> Export data</Button>
        <AddToNotebook spec={spec} disabled={!q.data || (!!s.limits && s.limits.notebooks === 0)} />
      </div>
    </div>
  );
}
