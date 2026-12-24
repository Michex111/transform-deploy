import { ContainerOnly } from "@/components/app/container-only";
import { isMissing, LoadErrorCard } from "@/components/app/load-error";
import { useRouter } from "@tanstack/react-router";
import { ListTree, RefreshCw, Search, Settings2 } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { useTrace, useTracingConfig } from "@/api/traces";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { CodeTabs } from "@/components/app/code-tabs";
import { Steps } from "@/components/app/steps";
import { TimeRange } from "@/components/app/time-range";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Kbd } from "@/components/ui/kbd";
import { Sheet } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";
import { parseTraceQuery, spanTree, type Span, type TraceRow } from "@/lib/traces";
import { useTraceView } from "./view";

export const fmtMs = (ms: number) => (ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : ms >= 10 ? `${Math.round(ms)}ms` : `${ms.toFixed(2)}ms`);
const clock = (t: number) => {
  const d = new Date(t);
  return `${d.toLocaleTimeString("en", { hour12: false })}.${String(d.getMilliseconds()).padStart(3, "0")}`;
};
const KIND_COLOR: Record<string, string> = { server: "var(--ds-blue-700)", client: "var(--ds-teal-700)", internal: "var(--ds-gray-600)", producer: "var(--ds-amber-700)", consumer: "var(--ds-amber-700)" };

/** The search box: `service:postgres status:error duration>100 checkout`. It runs on Enter or when you leave the box. */
function SearchBox({ value, onCommit }: { value: string; onCommit: (q: string) => void }) {
  const [text, setText] = useState(value);
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => setText(value), [value]);
  useEffect(() => {
    const down = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (e.key === "/" && !e.metaKey && !e.ctrlKey && t && !/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) && !t.isContentEditable) {
        e.preventDefault();
        ref.current?.focus();
      }
    };
    document.addEventListener("keydown", down);
    return () => document.removeEventListener("keydown", down);
  }, []);
  const parsed = useMemo(() => parseTraceQuery(text), [text]);
  const commit = () => {
    if (!("error" in parsed) && text.trim() !== value) onCommit(text.trim());
  };
  return (
    <div className="flex-1">
      <Input ref={ref} aria-label="Search spans" placeholder="Search spans: service:postgres status:error duration>100" left={<Search strokeWidth={1.5} />} right={<Kbd>/</Kbd>} value={text} onChange={(e) => setText(e.target.value)} onBlur={commit} onKeyDown={(e) => e.key === "Enter" && commit()} className="font-mono" />
      {"error" in parsed && <p role="alert" className="mt-1 text-[13px] text-red">{parsed.error}</p>}
    </div>
  );
}

/** One trace: the spans as a waterfall (name, a bar placed by start and length, duration) and the attributes of the one picked. */
function TraceSheet({ org, se, projectId, trace, onClose }: { org: string; se: string; projectId: string; trace: string; onClose: () => void }) {
  const q = useTrace(org, se, trace);
  const router = useRouter();
  const [picked, setPicked] = useState<string>();
  const tree = useMemo(() => (q.data ? spanTree(q.data.spans) : []), [q.data]);
  const root = tree[0]?.span;
  const start = Math.min(...(q.data?.spans.map((s) => s.start) ?? [0]));
  const end = Math.max(...(q.data?.spans.map((s) => s.start + s.duration_ms) ?? [1]));
  const total = Math.max(end - start, 0.001);
  const sel: Span | undefined = tree.find((x) => x.span.span_id === picked)?.span ?? root;
  const logs = () => router.history.push(`${paths.logs(org, projectId, se)}?since=${Math.floor((start - 1000) / 1000)}&until=${Math.ceil((end + 1000) / 1000)}`);
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={root?.name ?? "Trace"} description={q.data ? <span className="font-mono text-[13px]">{trace} · {fmtMs(total)} · {q.data.spans.length} spans</span> : undefined} footer={<><Button variant="secondary" onClick={onClose}>Close</Button><Button variant="primary" disabled={!q.data} onClick={logs}>View logs for this trace</Button></>}>
      {q.isLoadingError && !isMissing(q.error) ? <LoadErrorCard query={q} what="this trace" /> : q.isLoading ? (
        <Skeleton className="h-48" />
      ) : q.isError ? (
        <EmptyState icon={<ListTree strokeWidth={1.5} />} title="No such trace">It may be older than the retention period.</EmptyState>
      ) : (
        <div className="grid gap-5 py-2">
          <ul aria-label="Spans" className="overflow-hidden rounded-md bg-surface shadow-card">
            {tree.map(({ span, depth }) => (
              <li key={span.span_id}>
                <button aria-pressed={span.span_id === sel?.span_id} onClick={() => setPicked(span.span_id)} className={cn("grid h-10 w-full grid-cols-[minmax(0,40%)_1fr_64px] items-center gap-3 border-b border-line px-3 text-left last:border-0 hover:bg-hover", span.span_id === sel?.span_id && "bg-active")}>
                  <span className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: depth * 14 }}>
                    {span.status === "error" && <span aria-label="Error" className="size-1.5 shrink-0 rounded-full bg-red" />}
                    <span className="truncate font-mono text-[13px]">{span.name}</span>
                  </span>
                  <span className="relative h-3 rounded-sm bg-hover" aria-hidden>
                    <span className="absolute inset-y-0 rounded-sm" style={{ left: `${((span.start - start) / total) * 100}%`, width: `max(2px, ${(span.duration_ms / total) * 100}%)`, background: span.status === "error" ? "var(--ds-red-700)" : KIND_COLOR[span.kind] }} />
                  </span>
                  <span className="num text-right text-muted">{fmtMs(span.duration_ms)}</span>
                </button>
              </li>
            ))}
          </ul>
          {sel && (
            <section aria-label="Span attributes">
              <h3 className="mb-2 font-medium">{sel.name}</h3>
              <dl className="grid grid-cols-[minmax(0,40%)_1fr] gap-x-4 gap-y-1.5 rounded-md bg-surface p-3 shadow-card">
                {[["service", sel.service], ["kind", sel.kind], ["status", sel.status], ["duration", fmtMs(sel.duration_ms)], ["span id", sel.span_id], ...Object.entries(sel.attributes)].map(([k, v]) => (
                  <div key={k} className="contents">
                    <dt className="truncate text-muted">{k}</dt>
                    <dd className="break-all font-mono text-[13px]">{v}</dd>
                  </div>
                ))}
              </dl>
            </section>
          )}
        </div>
      )}
    </Sheet>
  );
}

/** How to send spans: the OTLP endpoint and token of this service, and what to run. */
function ConfigureSheet({ org, se, open, onOpenChange }: { org: string; se: string; open: boolean; onOpenChange: (o: boolean) => void }) {
  const cfg = useTracingConfig(org, se, open).data;
  const endpoint = cfg?.endpoint ?? "…";
  const env = `OTEL_EXPORTER_OTLP_ENDPOINT=${endpoint.replace(/\/v1\/traces$/, "")}\nOTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer ${cfg?.token ?? "…"}\nOTEL_SERVICE_NAME=my-service`;
  const row = (label: string, value: string) => (
    <div className="flex items-center gap-2">
      <span className="w-20 shrink-0 text-muted">{label}</span>
      <code className="min-w-0 flex-1 truncate rounded-md bg-surface px-2 py-1.5 font-mono text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)]">{value}</code>
      <CopyButton value={value} label={`Copy ${label.toLowerCase()}`} />
    </div>
  );
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Configure Tracing" description="Send OpenTelemetry spans from your app and they show up here." footer={<Button variant="secondary" onClick={() => onOpenChange(false)}>Done</Button>}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6 py-2">
        <div className="grid grid-cols-[minmax(0,1fr)] gap-2">{row("Endpoint", endpoint)}{row("Token", cfg?.token ?? "…")}</div>
        <Steps
          steps={[
            { title: "Install the OpenTelemetry SDK", children: <CodeTabs label="Install" tabs={[{ label: "Node", code: "npm i @opentelemetry/sdk-node @opentelemetry/auto-instrumentations-node @opentelemetry/exporter-trace-otlp-http" }, { label: "Python", code: "pip install opentelemetry-distro opentelemetry-exporter-otlp" }, { label: "Go", code: "go get go.opentelemetry.io/otel go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp" }]} /> },
            { title: "Point it at Transform", description: "Set these in the service's environment variables, then redeploy.", children: <CodeTabs label="Environment" tabs={[{ label: ".env", code: env }]} /> },
            { title: "Send a request", description: "Spans appear in the list a few seconds after the request finishes." },
          ]}
        />
      </div>
    </Sheet>
  );
}

export const TracesPage = () => <ContainerOnly title="Traces"><TracesView /></ContainerOnly>;

function TracesView() {
  const v = useTraceView();
  const [configure, setConfigure] = useState(false);
  const gates = rangeGates(usePlatformLimits(v.org).data?.limits);
  const { data, isLoading, isError, error, isFetching, refetch } = v.query;
  const items = data?.items ?? [];
  const open = (id: string) => v.set({ trace: id });
  const empty = (
    <EmptyState icon={<ListTree strokeWidth={1.5} />} title={`No ${v.list === "spans" ? "Spans" : "Traces"} in This Time Range`} action={<Button variant="secondary" onClick={() => setConfigure(true)}>Configure Tracing</Button>}>
      {v.filters.q || v.filters.status.length || v.filters.service.length ? "Nothing matches the search and filters. Reset them or widen the range." : "Configure tracing for this service, then send a request to see traces."}
    </EmptyState>
  );
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Traces" description="Follow a request through the service and everything it calls." actions={<Button variant="secondary" onClick={() => setConfigure(true)}><Settings2 strokeWidth={1.5} /> Configure Tracing</Button>} />
      <div className="mb-4 flex flex-wrap items-start gap-2">
        <SearchBox value={v.filters.q} onCommit={(q) => v.set({ q: q || undefined })} />
        <Button variant="secondary" aria-pressed={v.live} onClick={() => v.set({ live: v.live ? undefined : 1 })}>
          <span aria-hidden className={cn("size-2 rounded-full", v.live ? "animate-pulse bg-teal" : "bg-[var(--ds-gray-600)]")} /> Live
        </Button>
        <Button variant="secondary" size="icon" aria-label="Refresh" onClick={() => void refetch()}><RefreshCw className={cn(isFetching && "animate-spin")} strokeWidth={1.5} /></Button>
        <TimeRange {...v.range} gates={gates} />
      </div>
      {isError ? (
        <p role="alert" className="text-red">{error.message}</p>
      ) : v.list === "spans" ? (
        <DataTable
          rows={items as Span[]}
          getKey={(s) => s.span_id}
          loading={isLoading}
          empty={empty}
          onRowClick={(s) => open(s.trace_id)}
          columns={[
            { id: "time", header: "Time", cell: (s) => <span className="num text-muted">{clock(s.start)}</span>, sort: (s) => s.start },
            { id: "span", header: "Span", cell: (s) => <span className="flex items-center gap-2">{s.status === "error" && <span aria-label="Error" className="size-1.5 rounded-full bg-red" />}<span className="font-mono">{s.name}</span><span className="text-xs capitalize text-muted">{s.kind}</span></span>, sort: (s) => s.name },
            { id: "service", header: "Service", cell: (s) => s.service, sort: (s) => s.service },
            { id: "duration", header: "Duration", cell: (s) => <span className="num">{fmtMs(s.duration_ms)}</span>, sort: (s) => s.duration_ms },
          ]}
        />
      ) : (
        <DataTable
          rows={items as TraceRow[]}
          getKey={(t) => t.trace_id}
          loading={isLoading}
          empty={empty}
          onRowClick={(t) => open(t.trace_id)}
          columns={[
            { id: "time", header: "Time", cell: (t) => <span className="num text-muted">{clock(t.start)}</span>, sort: (t) => t.start },
            { id: "trace", header: "Trace", cell: (t) => <span className="flex items-center gap-2"><span className="font-mono">{t.method} {t.route}</span>{t.path !== t.route && <span className="font-mono text-muted">{t.path}</span>}</span>, sort: (t) => t.route },
            { id: "status", header: "Status", cell: (t) => <span className={cn("num", t.error && "text-red")}>{t.status_code}</span>, sort: (t) => t.status_code },
            { id: "spans", header: "Spans", cell: (t) => <span className="num">{t.span_count}</span>, sort: (t) => t.span_count },
            { id: "duration", header: "Duration", cell: (t) => <span className="num">{fmtMs(t.duration_ms)}</span>, sort: (t) => t.duration_ms },
          ]}
        />
      )}
      {data && data.total > items.length && <p className="mt-2 text-center text-muted">Showing the latest {items.length} of {data.total}. Narrow the search to see the rest.</p>}
      {v.trace && <TraceSheet org={v.org} se={v.se} projectId={v.projectId} trace={v.trace} onClose={() => v.set({ trace: undefined })} />}
      <ConfigureSheet org={v.org} se={v.se} open={configure} onOpenChange={setConfigure} />
    </div>
  );
}
