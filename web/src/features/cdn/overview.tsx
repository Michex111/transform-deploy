import { LoadErrorCard } from "@/components/app/load-error";
import { ArrowUpRight, ListOrdered } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useCdnSummary } from "@/api/cdn";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Sparkline } from "@/components/app/sparkline";
import { TimeRange } from "@/components/app/time-range";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/cn";
import { bytes, number } from "@/lib/format";
import { useServiceType } from "@/lib/service-type";
import { ROUTING_ORDER } from "@/lib/cdn";
import { OrderSheet, pct, useCdn } from "./shared";

function Metric({ label, value, tone, series, color }: { label: string; value: ReactNode; tone?: "ok" | "warn"; series: number[]; color?: string }) {
  return (
    <li className="flex h-14 items-center gap-3 border-t border-line px-4 first:border-0">
      <span className="flex-1 text-muted">{label}</span>
      <span className="w-24"><Sparkline data={series.map((v) => ({ v }))} dataKey="v" color={color} /></span>
      <span className="inline-flex h-7 min-w-16 items-center justify-center rounded-md bg-active px-2"><span className={`num font-medium ${tone === "ok" ? "text-teal" : tone === "warn" ? "text-amber" : ""}`}>{value}</span></span>
    </li>
  );
}

function Panel({ title, href, children }: { title: string; href: string; children: ReactNode }) {
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <NavLink href={href} aria-label={`Open ${title} in Observability`} className="text-muted hover:text-fg"><ArrowUpRight className="size-4" strokeWidth={1.5} /></NavLink>
      </CardHeader>
      <ul>{children}</ul>
    </Card>
  );
}

export function CdnOverview() {
  const cdn = useCdn();
  const isStatic = useServiceType(cdn.org, cdn.projectId, cdn.se) === "static"; // only a static site has files to serve
  const [order, setOrder] = useState(false);
  const [list, setList] = useState<"routers" | "hosts">("routers");
  const q = useCdnSummary(cdn.org, cdn.se, cdn.range);
  const s = q.data;
  const rows = (list === "routers" ? s?.routers : s?.hosts) ?? [];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title="CDN"
        description="Where requests enter, what the edge answers itself, and what it passes on to the service."
        actions={
          <>
            <TimeRange {...cdn.range} gates={cdn.gates} />
            <Button variant="secondary" onClick={() => setOrder(true)}><ListOrdered strokeWidth={1.5} /> View Routing Order</Button>
          </>
        }
      />
      <Card role="region" aria-label="Edge">
        <CardHeader>
          <CardTitle>Traffic by</CardTitle>
          <Segmented label="Group" value={list} onChange={setList} options={[{ value: "routers", label: "Edge routers" }, { value: "hosts", label: "Hosts" }]} />
        </CardHeader>
        {q.isLoadingError ? <LoadErrorCard query={q} what="CDN traffic" /> : q.isLoading ? (
          <Skeleton className="m-4 h-28" />
        ) : rows.length === 0 ? (
          <p className="px-4 pb-6 pt-2 text-center text-muted">No requests in this time range.</p>
        ) : (
          <ul className="pb-2">
            {rows.map((r) => (
              <li key={r.name} className="flex items-center gap-3 px-4 py-2">
                <span className="w-44 truncate font-mono">{r.name}</span>
                <span aria-hidden className="h-2 flex-1 overflow-hidden rounded-full bg-active"><span className="block h-full rounded-full bg-blue" style={{ width: `${Math.max(2, r.share * 100)}%` }} /></span>
                <span className="num w-12 text-right font-medium">{pct(r.share)}</span>
                <span className="num w-16 text-right text-muted">{number(r.requests)}</span>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <div className={cn("mt-4 grid gap-4", isStatic ? "lg:grid-cols-3" : "lg:grid-cols-2")}>
        {q.isLoadingError ? null : q.isLoading || !s ? (
          [0, 1, 2].map((i) => <Skeleton key={i} className="h-48" />)
        ) : (
          <>
            <Panel title="CDN Requests" href={cdn.obs("edge-requests")}>
              <Metric label="Requests" value={number(s.requests.total)} series={s.requests.series} />
              <Metric label="Error Rate (5xx)" value={pct(s.requests.error_rate)} tone={s.requests.error_rate > 0.02 ? "warn" : "ok"} series={s.requests.errors} color="var(--ds-red-700)" />
              <Metric label="TTFB (p90)" value={`${s.requests.ttfb_p90}ms`} series={s.requests.ttfb} />
            </Panel>
            <Panel title="CDN Caching" href={cdn.obs("caching")}>
              <Metric label="Hit Rate" value={pct(s.caching.hit_rate)} tone={s.caching.hit_rate >= 0.5 ? "ok" : undefined} series={s.caching.hit_series} />
              <Metric label="Misses" value={number(s.caching.misses)} series={s.caching.miss_series} />
              <Metric label="Bypasses" value={number(s.caching.bypasses)} series={s.caching.bypass_series} />
            </Panel>
            {isStatic && <Panel title="Static assets" href={cdn.obs("caching")}>
              {s.static.requests === 0 ? (
                <li className="px-4 pb-6 pt-2 text-center text-muted">This service has not served any files in this time range.</li>
              ) : (
                <>
                  <Metric label="Bytes served" value={bytes(s.static.bytes)} series={s.static.series} />
                  {s.static.top.slice(0, 3).map((f) => (
                    <li key={f.path} className="flex h-10 items-center gap-3 border-t border-line px-4"><span className="min-w-0 flex-1 truncate font-mono">{f.path}</span><Pill>{bytes(f.bytes)}</Pill></li>
                  ))}
                </>
              )}
            </Panel>}
          </>
        )}
      </div>
      <OrderSheet open={order} onOpenChange={setOrder} title="Routing Order" description="Every request passes these stages in order. The first one that answers ends it." stages={ROUTING_ORDER} />
    </div>
  );
}
