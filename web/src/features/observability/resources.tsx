import { LoadErrorCard, type Loadable } from "@/components/app/load-error";
import { useRouter } from "@tanstack/react-router";
import { ChevronLeft, Hammer } from "lucide-react";
import { useDeployments } from "@/api/hooks";
import { useObsQuery, type ObsSummary } from "@/api/observability";
import type { EdgeGroup, EdgeGroupRow } from "@/api/platform";
import { ChartCard } from "@/components/app/chart-card";
import { ContainerOnly } from "@/components/app/container-only";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { PillCell, ResourceTable, type GroupBy } from "@/components/app/resource-table";
import { StatStrip } from "@/components/app/stat-strip";
import { StatusDot } from "@/components/app/status-dot";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { NavLink } from "@/components/app/nav-link";
import { Button } from "@/components/ui/button";
import type { Column } from "@/components/ui/data-table";
import { Skeleton } from "@/components/ui/skeleton";
import { number, shortSha, when, durationBetween } from "@/lib/format";
import { paths } from "@/lib/paths";
import { useServiceType, useStaticServices } from "@/lib/service-type";
import type { QuerySpec } from "@/lib/observability";
import { COLOR, axisOf, bucketRows, chartSeries, ObsToolbar, pct, serviceObs, total, useExplore, useObs, useObsScope, type ChartSpec } from "./shared";
import { MetricsPage } from "@/features/metrics/metrics";

const ms = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(1)}s` : `${Math.round(n)}ms`);
const pctText = (n: number) => `${n < 10 ? n.toFixed(1) : Math.round(n)}%`;
const label = (k: string) => k || "—";

/** The charts of a page: a legend that toggles series, an Explore query button, and ⤢. */
function ChartGrid({ specs, d, loading, query, fmt = (n) => number(n), cols = 2 }: { specs: ChartSpec[]; d?: ObsSummary; loading: boolean; query?: Loadable; fmt?: (n: number) => string; cols?: 1 | 2 }) {
  const s = useObsScope();
  const explore = useExplore();
  const ax = axisOf(s);
  if (query?.isLoadingError) return <LoadErrorCard query={query} what="these charts" />;
  return (
    <div className={cols === 2 ? "grid gap-4 md:grid-cols-2" : "grid gap-4"}>
      {specs.map((c) =>
        loading ? (
          <Skeleton key={c.title} className="h-60" />
        ) : (
          <ChartCard key={c.title} title={c.title} data={bucketRows(d, c.keys.map((k) => k.key))} series={chartSeries(c, d, c.unit === "bytes" ? (n) => number(n, "bytes") : fmt)} yFormat={c.unit === "bytes" ? (n) => number(n, "bytes") : fmt} legend expandable onExplore={c.explore ? () => explore(c.explore!) : undefined} {...ax} />
        ),
      )}
    </div>
  );
}

const REQUESTS: ChartSpec = { title: "Edge Requests", unit: "count", keys: [{ key: "requests", label: "Requests", color: COLOR.BLUE }, { key: "s4xx", label: "4XX", color: COLOR.AMBER }, { key: "s5xx", label: "5XX", color: COLOR.RED }], explore: { metric: "requests", agg: "sum", by: ["status"] } };
const TRANSFER: ChartSpec = { title: "Data Transfer", unit: "bytes", keys: [{ key: "bytes_out", label: "Out", color: COLOR.BLUE }, { key: "bytes_in", label: "In", color: COLOR.AMBER }], explore: { metric: "bytes_out", agg: "sum", by: ["service"] } };
const RESPONSES: ChartSpec = { title: "Service Requests", unit: "count", keys: [{ key: "s2xx", label: "2XX", color: COLOR.TEAL }, { key: "s3xx", label: "3XX", color: COLOR.GRAY }, { key: "s4xx", label: "4XX", color: COLOR.AMBER }, { key: "s5xx", label: "5XX", color: COLOR.RED }], explore: { metric: "requests", agg: "sum", by: ["status"] } };
const CACHE: ChartSpec = { title: "Cache", unit: "count", keys: [{ key: "hit", label: "Hit", color: COLOR.TEAL }, { key: "miss", label: "Miss", color: COLOR.AMBER }, { key: "bypass", label: "Bypass", color: COLOR.GRAY }], explore: { metric: "requests", agg: "sum", by: ["cache"] } };

/** The table of services (org pages) or routes (service pages): Requests, Errors, p75. A service row goes to that service's own page. */
function ServiceOrRouteTable({ rows, loading, query, to }: { rows: EdgeGroupRow[]; loading: boolean; query?: Loadable; to: string }) {
  const s = useObsScope();
  const router = useRouter();
  const org = s.scope === "org";
  const cols: Column<EdgeGroupRow>[] = [
    { id: "key", header: org ? "Service" : "Route", cell: (r) => <span className={org ? "font-medium" : "font-mono"}>{label(r.key)}</span>, sort: (r) => r.key },
    { id: "requests", header: "Requests", cell: (r) => <PillCell value={number(r.requests)} series={r.series} />, sort: (r) => r.requests },
    { id: "errors", header: "Error Rate", cell: (r) => <span className="num">{pctText(pct(r.errors, r.requests))}</span>, sort: (r) => pct(r.errors, r.requests) },
    { id: "p75", header: "P75 Response Time", cell: (r) => <span className="num">{r.requests ? ms(r.p75_ms) : "—"}</span>, sort: (r) => r.p75_ms },
  ];
  const open = (r: EdgeGroupRow) => {
    if (org) {
      const href = serviceObs(s.org, r.project_id, r.ref, to);
      if (href) void router.history.push(href);
    } else void router.history.push(`${paths.serviceArea(s.org, s.projectId!, s.se!, "observability", "services/route")}?path=${encodeURIComponent(r.key)}`);
  };
  return <ResourceTable columns={cols} rows={rows} getKey={(r) => r.key} loading={loading} query={query} what="traffic" search={{ placeholder: org ? "Search services…" : "Search routes…", text: (r) => r.key }} onRowClick={open} empty={<EmptyState icon={<Hammer strokeWidth={1.5} />} title="No requests in this range">Send traffic to the service, or widen the time range.</EmptyState>} />;
}

function ObsUpsell({ s }: { s: ReturnType<typeof useObsScope> }) {
  const router = useRouter();
  if (!s.limits || s.limits.observability_plus) return null;
  return (
    <div className="mb-4">
      <UpsellBanner dismissKey="obs-plus" actionLabel="Upgrade" onAction={() => void router.history.push(paths.billing(s.org))}>
        <b>Upgrade to Pro</b> to get custom alerts, custom queries and 30-day retention.
      </UpsellBanner>
    </div>
  );
}

// -- Overview ------------------------------------------------------------------------------------------------------------
export function ObservabilityOverview() {
  const o = useObs(useObsScope().scope === "org" ? "service" : "route");
  const rows = o.q.data?.groups ?? [];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Observability" description={o.scope === "org" ? "Traffic across every service in this organization." : "Traffic, errors and latency for this service."} />
      <ObsToolbar s={o} envs={o.q.data?.environments} />
      <ObsUpsell s={o} />
      <ChartGrid specs={[REQUESTS, TRANSFER, RESPONSES, CACHE]} d={o.q.data} loading={o.q.isLoading} query={o.q} />
      <div className="mt-6">
        <ServiceOrRouteTable rows={rows} loading={o.q.isLoading} query={o.q} to="" />
      </div>
    </div>
  );
}

// -- Services (routes) ---------------------------------------------------------------------------------------------------
export function ServicesPage() {
  const o = useObs(useObsScope().scope === "org" ? "service" : "route");
  const d = o.q.data;
  const tot = total(d, "requests");
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Services" description={o.scope === "org" ? "Requests, errors and latency by service." : "Requests, errors and latency by route."} />
      <ObsToolbar s={o} envs={d?.environments} />
      <ChartGrid specs={[{ ...RESPONSES, title: "Invocations", keys: RESPONSES.keys.filter((k) => k.key !== "s3xx") }, { title: "Error Rate", unit: "count", keys: [{ key: "s5xx", label: "5XX", color: COLOR.RED }], explore: { metric: "errors", agg: "sum", by: o.scope === "org" ? ["service"] : ["route"] } }]} d={d} loading={o.q.isLoading} query={o.q} />
      <div className="my-4">
        <StatStrip stats={[
          { label: "Requests", value: number(tot) },
          { label: "Error Rate", tag: "%", value: pctText(pct(total(d, "s5xx"), tot)) },
          { label: "Cache Hit Rate", tag: "%", value: pctText(pct(total(d, "hit"), tot)) },
          { label: "Data Transfer", tag: "Out", value: number(total(d, "bytes_out"), "bytes") },
        ]} />
      </div>
      <ServiceOrRouteTable rows={d?.groups ?? []} loading={o.q.isLoading} query={o.q} to="services" />
    </div>
  );
}

/** One route: its requests, errors and response times, and which hostnames asked for it. */
export function RouteDetailPage() {
  const at = useObsScope();
  const type = useServiceType(at.org, at.projectId, at.se);
  const s = useObsScope();
  const router = useRouter();
  const path = typeof s.search.path === "string" ? s.search.path : String(s.search.path ?? "");
  const filter = [[{ id: "route", attr: "route", op: "eq", value: path }]];
  const spec = (q: Partial<QuerySpec>): QuerySpec => ({ metric: "requests", agg: "sum", by: [], filter, service_env: s.se, env: s.env, ...q });
  const req = useObsQuery(s.org, spec({}), s.range);
  const err = useObsQuery(s.org, spec({ metric: "errors" }), s.range);
  const lat = useObsQuery(s.org, spec({ metric: "latency", agg: "avg" }), s.range);
  const p75 = useObsQuery(s.org, spec({ metric: "latency", agg: "p75" }), s.range);
  const p95 = useObsQuery(s.org, spec({ metric: "latency", agg: "p95" }), s.range);
  const hosts = useObsQuery(s.org, spec({ by: ["host"] }), s.range);
  const hostLat = useObsQuery(s.org, spec({ metric: "latency", agg: "p75", by: ["host"] }), s.range);
  const ax = axisOf(s);
  const rows = (r: typeof req) => (r.data?.ts ?? []).map((t, i) => ({ t, v: r.data!.rows[0]?.values[i] ?? 0 }));
  const merge = (named: [string, typeof req][]) => (req.data?.ts ?? []).map((t, i) => Object.fromEntries([["t", t], ...named.map(([k, r]) => [k, rows(r)[i]?.v ?? 0] as const)])) as Record<string, number>[];
  const base = paths.serviceArea(s.org, s.projectId ?? "", s.se ?? "", "observability", "services");
  const loading = req.isLoading || err.isLoading || lat.isLoading;
  const tot = (r: typeof req) => r.data?.rows[0]?.total ?? 0;
  const latency = (r: typeof req) => ms(tot(r));
  const hostRows = (hosts.data?.rows ?? []).map((r) => ({ host: r.key.host ?? "", requests: r.total, p75: hostLat.data?.rows.find((x) => x.key.host === r.key.host)?.total ?? 0, series: r.values }));
  return (
    <div className="mx-auto max-w-6xl p-6">
      <NavLink href={base} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-fg"><ChevronLeft className="size-4" strokeWidth={1.5} /> Back</NavLink>
      <PageHeader
        title={<span className="font-mono">{path || "—"}</span>}
        actions={
          <div className="flex items-center gap-2">
            {type === "container" && <Button variant="secondary" onClick={() => void router.history.push(`${paths.logs(s.org, s.projectId ?? "", s.se ?? "")}?q=${encodeURIComponent(path)}`)}>Logs</Button>}
          </div>
        }
      />
      <ObsToolbar s={s} />
      {req.isLoadingError ? (
        <LoadErrorCard query={req} what="this route" />
      ) : loading ? (
        <Skeleton className="h-60" />
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          <ChartCard title="Invocations" legend expandable data={merge([["requests", req], ["errors", err]])} series={[{ key: "requests", label: "Requests", color: COLOR.BLUE, value: number(tot(req)) }, { key: "errors", label: "5XX", color: COLOR.RED, value: number(tot(err)) }]} yFormat={(n) => number(n)} {...ax} />
          <ChartCard title="Response Time" legend expandable data={merge([["avg", lat], ["p75", p75], ["p95", p95]])} series={[{ key: "avg", label: "Average", color: COLOR.BLUE, value: latency(lat) }, { key: "p75", label: "P75", color: COLOR.AMBER, value: latency(p75) }, { key: "p95", label: "P95", color: COLOR.RED, value: latency(p95) }]} yFormat={(n) => ms(n)} {...ax} />
        </div>
      )}
      <div className="my-4">
        <StatStrip stats={[{ label: "Requests", value: number(tot(req)) }, { label: "Error Rate", tag: "%", value: pctText(pct(tot(err), tot(req))) }, { label: "Response Time", tag: "P75", value: latency(p75) }, { label: "Response Time", tag: "P95", value: latency(p95) }]} />
      </div>
      <ResourceTable
        rows={hostRows}
        getKey={(r) => r.host}
        loading={hosts.isLoading}
        query={hosts}
        search={{ placeholder: "Search hostnames…", text: (r) => r.host }}
        columns={[
          { id: "host", header: "Hostname", cell: (r) => <span className="font-mono">{label(r.host)}</span>, sort: (r) => r.host },
          { id: "requests", header: "Requests", cell: (r) => <PillCell value={number(r.requests)} series={r.series} />, sort: (r) => r.requests },
          { id: "p75", header: "P75 Response Time", cell: (r) => <span className="num">{ms(r.p75)}</span>, sort: (r) => r.p75 },
        ]}
      />
    </div>
  );
}

// -- Edge Requests ----------------------------------------------------------------------------------------------------------
const BY: GroupBy["options"] = [
  { value: "route", label: "Routes" },
  { value: "path", label: "Paths" },
  { value: "bot", label: "Bot Name" },
  { value: "host", label: "Hostname" },
  { value: "country", label: "Country" },
  { value: "ua", label: "User Agent" },
  { value: "referrer", label: "Referrer" },
  { value: "ip", label: "Client IP" },
  { value: "method", label: "Method" },
  { value: "status", label: "Status" },
  { value: "router", label: "Edge Router" },
];
export function EdgeRequestsPage() {
  const s0 = useObsScope();
  const by = (BY.find((o) => o.value === s0.search.by)?.value ?? "route") as EdgeGroup;
  const o = useObs(by, 100);
  const d = o.q.data;
  const rows = (d?.groups ?? []).filter((r) => by !== "bot" || r.key !== "");
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Edge Requests" description="Every request the edge answered, and how it was served." />
      <ObsToolbar s={o} envs={d?.environments} />
      <ChartGrid specs={[REQUESTS, { title: "Responses", unit: "count", keys: RESPONSES.keys, explore: RESPONSES.explore }]} d={d} loading={o.q.isLoading} query={o.q} />
      <div className="mt-6">
        <ResourceTable
          rows={rows}
          getKey={(r) => r.key}
          loading={o.q.isLoading} query={o.q}
          groupBy={{ options: BY, value: by, onChange: (v) => o.set({ by: v === "route" ? undefined : v }) }}
          search={{ placeholder: "Search…", text: (r) => r.key }}
          columns={[
            { id: "key", header: BY.find((x) => x.value === by)?.label ?? "Value", cell: (r) => <span className="font-mono">{label(r.key)}</span>, sort: (r) => r.key },
            { id: "requests", header: "Requests", cell: (r) => <PillCell value={number(r.requests)} series={r.series} />, sort: (r) => r.requests },
            { id: "cached", header: "Cached", cell: (r) => <span className="num">{pctText(pct(r.cached, r.requests))}</span>, sort: (r) => pct(r.cached, r.requests) },
          ]}
        />
      </div>
    </div>
  );
}

// -- Caching -----------------------------------------------------------------------------------------------------------------
export function CachingPage() {
  const o = useObs(useObsScope().scope === "org" ? "service" : "path", 100);
  const d = o.q.data;
  const tot = total(d, "requests");
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Caching" description="How much of the traffic the edge cache answered." />
      <ObsToolbar s={o} envs={d?.environments} />
      <ChartGrid specs={[CACHE]} d={d} loading={o.q.isLoading} query={o.q} cols={1} />
      <div className="my-4">
        <StatStrip stats={[{ label: "Hit Rate", tag: "%", value: pctText(pct(total(d, "hit"), tot)) }, { label: "Hits", value: number(total(d, "hit")) }, { label: "Misses", value: number(total(d, "miss")) }, { label: "Bypasses", value: number(total(d, "bypass")) }]} />
      </div>
      <ResourceTable
        rows={d?.groups ?? []}
        getKey={(r) => r.key}
        loading={o.q.isLoading} query={o.q}
        search={{ placeholder: "Search…", text: (r) => r.key }}
        columns={[
          { id: "key", header: o.scope === "org" ? "Service" : "Path", cell: (r) => <span className="font-mono">{label(r.key)}</span>, sort: (r) => r.key },
          { id: "requests", header: "Requests", cell: (r) => <PillCell value={number(r.requests)} series={r.series} />, sort: (r) => r.requests },
          { id: "hit", header: "Hit Rate", cell: (r) => <span className="num">{pctText(pct(r.cached, r.requests))}</span>, sort: (r) => pct(r.cached, r.requests) },
          { id: "miss", header: "Misses", cell: (r) => <span className="num">{number(r.miss)}</span>, sort: (r) => r.miss },
          { id: "bypass", header: "Bypasses", cell: (r) => <span className="num">{number(r.bypass)}</span>, sort: (r) => r.bypass },
        ]}
      />
    </div>
  );
}

// -- Data Transfer -----------------------------------------------------------------------------------------------------------
export function DataTransferPage() {
  const o = useObs(useObsScope().scope === "org" ? "service" : "route", 100);
  const d = o.q.data;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Data Transfer" description="Bytes sent to and received from clients." />
      <ObsToolbar s={o} envs={d?.environments} />
      <ChartGrid specs={[TRANSFER]} d={d} loading={o.q.isLoading} query={o.q} cols={1} />
      <div className="mt-6">
        <ResourceTable
          rows={d?.groups ?? []}
          getKey={(r) => r.key}
          loading={o.q.isLoading} query={o.q}
          search={{ placeholder: "Search…", text: (r) => r.key }}
          columns={[
            { id: "key", header: o.scope === "org" ? "Service" : "Route", cell: (r) => <span className="font-mono">{label(r.key)}</span>, sort: (r) => r.key },
            { id: "out", header: "Data Transfer Out", cell: (r) => <PillCell value={number(r.bytes_out, "bytes")} />, sort: (r) => r.bytes_out },
            { id: "in", header: "Data Transfer In", cell: (r) => <span className="num">{number(r.bytes_in, "bytes")}</span>, sort: (r) => r.bytes_in },
          ]}
        />
      </div>
    </div>
  );
}

// -- Builds ------------------------------------------------------------------------------------------------------------------
export function BuildsPage() {
  const s = useObsScope();
  const q = useDeployments(s.org, s.se);
  const items = q.data ?? [];
  const failed = items.filter((d) => d.status === "failed").length;
  const done = items.filter((d) => d.status === "succeeded").length;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Builds" description={s.scope === "org" ? "Builds are listed per service. Open one to see its builds." : "Deployments of this service and how each one went."} />
      {s.scope === "org" ? <BuildsByService /> : (
        <>
          <div className="mb-4"><StatStrip stats={[{ label: "Deployments", value: String(items.length) }, { label: "Succeeded", value: String(done) }, { label: "Failed", value: String(failed) }]} /></div>
          <ResourceTable
            rows={items}
            getKey={(d) => d.id}
            query={q} what="builds" loading={q.isLoading}
            search={{ placeholder: "Search by commit or status…", text: (d) => `${d.sha} ${d.status}` }}
            columns={[
              { id: "sha", header: "Commit", cell: (d) => <NavLink href={paths.deployment(s.org, s.projectId!, s.se!, d.id)} className="font-mono hover:underline">{shortSha(d.sha)}</NavLink>, sort: (d) => d.sha },
              { id: "status", header: "Status", cell: (d) => <StatusDot status={d.status === "succeeded" ? "ready" : d.status === "failed" ? "error" : d.status === "in_progress" ? "building" : "canceled"} label={d.status.replace("_", " ")} className="capitalize" />, sort: (d) => d.status },
              { id: "trigger", header: "Trigger", cell: (d) => <span className="capitalize">{d.trigger.replace("_", " ")}</span>, sort: (d) => d.trigger },
              { id: "duration", header: "Duration", cell: (d) => <span className="num">{durationBetween(d.started_at, d.finished_at) ?? "—"}</span> },
              { id: "created", header: "Created", cell: (d) => <span className="text-muted">{when(d.created_at)}</span>, sort: (d) => d.created_at },
            ]}
          />
        </>
      )}
    </div>
  );
}

function BuildsByService() {
  const o = useObs("service");
  return (
    <>
      <ObsToolbar s={o} envs={o.q.data?.environments} />
      <ServiceOrRouteTable rows={o.q.data?.groups ?? []} loading={o.q.isLoading} query={o.q} to="builds" />
    </>
  );
}

// -- Instances (the Phase 7 metrics) -----------------------------------------------------------------------------------------
export function InstancesPage() {
  const s = useObsScope();
  if (s.scope === "org") return <InstancesByService />;
  return <ContainerOnly title="Instances"><MetricsPage /></ContainerOnly>;
}
function InstancesByService() {
  const o = useObs("service");
  const isStatic = useStaticServices(o.org); // they have no instances to look into
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Instances" description="CPU, memory and restarts are per instance. Open a service to see them." />
      <ObsToolbar s={o} envs={o.q.data?.environments} />
      <ServiceOrRouteTable rows={(o.q.data?.groups ?? []).filter((r) => !isStatic(r.ref ?? ""))} loading={o.q.isLoading} query={o.q} to="instances" />
    </div>
  );
}
