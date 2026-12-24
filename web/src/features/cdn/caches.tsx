import { ArrowUpRight, ListOrdered } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useCdnSummary, usePurge, usePurges } from "@/api/cdn";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Sparkline } from "@/components/app/sparkline";
import { TimeRange } from "@/components/app/time-range";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { cn } from "@/lib/cn";
import { bytes, number, when } from "@/lib/format";
import { useServiceType } from "@/lib/service-type";
import { CACHE_ORDER, LAYERS, PURGE_KINDS, purgeError, purgeText, splitList, type PurgeKind, type PurgeLayer } from "@/lib/cdn";
import { Eraser } from "lucide-react";
import { OrderSheet, RouteTabs, pct, useCdn, type Cdn } from "./shared";

const TABS = [{ value: "purge", label: "Purge Cache", sub: "caches" }, { value: "history", label: "History", sub: "caches/history" }];

function Header({ cdn, order }: { cdn: Cdn; order: () => void }) {
  return (
    <PageHeader
      title="Caches"
      description="What the edge keeps, and how to clear it."
      actions={
        <>
          <TimeRange {...cdn.range} gates={cdn.gates} />
          <Button variant="secondary" onClick={order}><ListOrdered strokeWidth={1.5} /> Review Cache Order</Button>
        </>
      }
    />
  );
}

function CacheCards({ cdn }: { cdn: Cdn }) {
  const s = useCdnSummary(cdn.org, cdn.se, cdn.range).data;
  const isStatic = useServiceType(cdn.org, cdn.projectId, cdn.se) === "static";
  const card = (title: string, href: string, big: string, hint: string, series?: number[]) => (
    <Card role="region" aria-label={title}>
      <CardHeader><CardTitle>{title}</CardTitle><NavLink href={href} aria-label={`Open ${title} in Observability`} className="text-muted hover:text-fg"><ArrowUpRight className="size-4" strokeWidth={1.5} /></NavLink></CardHeader>
      <div className="flex items-end justify-between gap-4 px-4 pb-4">
        <div><div className="num text-2xl font-semibold tracking-[var(--tracking-title)]">{s ? big : "…"}</div><div className="text-muted">{hint}</div></div>
        {series && <div className="w-32"><Sparkline data={series.map((v) => ({ v }))} dataKey="v" /></div>}
      </div>
    </Card>
  );
  return (
    <div className={cn("grid gap-4", isStatic && "md:grid-cols-2")}>
      {card("Edge cache", cdn.obs("caching"), pct(s?.caching.hit_rate ?? 0), `hit rate · ${number(s?.caching.hits ?? 0)} hits, ${number(s?.caching.misses ?? 0)} misses`, s?.caching.hit_series)}
      {isStatic && card("Static site", cdn.obs("caching"), bytes(s?.static.bytes ?? 0), `served · ${number(s?.static.requests ?? 0)} file requests`, s?.static.series)}
    </div>
  );
}

function PurgeForm({ cdn }: { cdn: Cdn }) {
  const purge = usePurge(cdn.org, cdn.se);
  const [kind, setKind] = useState<PurgeKind>("tag");
  const [text, setText] = useState("");
  const [layer, setLayer] = useState<PurgeLayer>("edge");
  const [confirm, setConfirm] = useState(false);
  const error = purgeError(kind, text);
  const run = () =>
    purge.mutateAsync({ kind, tags: kind === "tag" ? splitList(text) : undefined, paths: kind === "path" ? splitList(text) : undefined, layer: kind === "all" ? layer : undefined }).then(
      () => { toast.success("Purge requested"); setText(""); },
      (e: Error) => toast.error(e.message),
    );
  return (
    <Card className="mt-4">
      <div className="p-4">
        <h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">Purge Cache</h2>
        <p className="mt-1 text-muted">Clear cached responses so the next request fetches fresh data. Which content do you want to purge?</p>
        <div className="mt-4"><RadioCards label="Content to purge" value={kind} onChange={(k) => { setKind(k); setText(""); }} options={PURGE_KINDS} /></div>
        {kind !== "all" && (
          <div className="mt-4 max-w-xl">
            <Field label={kind === "tag" ? "Cache Tags" : "Paths"} hint={kind === "tag" ? "A comma-separated list of case-sensitive strings." : "A comma-separated list. A path ending in / purges everything under it."}>
              <Input aria-label={kind === "tag" ? "Cache Tags" : "Paths"} placeholder={kind === "tag" ? "tag1,tag2" : "/blog/,/assets/app.js"} className="font-mono" value={text} onChange={(e) => setText(e.target.value)} />
            </Field>
          </div>
        )}
        {kind === "all" && (
          <div className="mt-4">
            <div className="mb-2 font-medium">From which cache layer?</div>
            <RadioCards label="Cache layer" value={layer} onChange={setLayer} options={LAYERS} />
          </div>
        )}
      </div>
      <div className="flex items-center justify-end gap-3 border-t border-line px-4 py-3">
        {error && text !== "" && <span role="alert" className="mr-auto text-red">{error}</span>}
        <Button variant={kind === "all" ? "danger" : "primary"} disabled={!cdn.canEdit || !!error || purge.isPending} onClick={() => (kind === "all" ? setConfirm(true) : void run())}><Eraser strokeWidth={1.5} /> Purge</Button>
      </div>
      <ConfirmDialog open={confirm} onOpenChange={setConfirm} title="Purge all content?" description={`Everything in the ${layer === "edge" ? "edge cache" : "static origin"} will be cleared. The next requests will be slow while it fills again.`} confirmLabel="Purge" tone="danger" onConfirm={run} />
    </Card>
  );
}

export function CdnCaches() {
  const cdn = useCdn();
  const [order, setOrder] = useState(false);
  return (
    <div className="mx-auto max-w-6xl p-6">
      <Header cdn={cdn} order={() => setOrder(true)} />
      <CacheCards cdn={cdn} />
      <div className="mt-6"><RouteTabs cdn={cdn} label="Cache pages" tabs={TABS} active="purge" /></div>
      <PurgeForm cdn={cdn} />
      <OrderSheet open={order} onOpenChange={setOrder} title="Cache Order" description="Where a request looks for an answer before it reaches the service." stages={CACHE_ORDER} />
    </div>
  );
}

export function CdnPurgeHistory() {
  const cdn = useCdn();
  const [order, setOrder] = useState(false);
  const q = usePurges(cdn.org, cdn.se);
  return (
    <div className="mx-auto max-w-6xl p-6">
      <Header cdn={cdn} order={() => setOrder(true)} />
      <CacheCards cdn={cdn} />
      <div className="mt-6"><RouteTabs cdn={cdn} label="Cache pages" tabs={TABS} active="history" /></div>
      <div className="mt-4">
        <DataTable query={q} what="the purge history"
          rows={q.data ?? []}
          getKey={(p) => p.id}
          loading={q.isLoading}
          empty={<EmptyState icon={<Eraser strokeWidth={1.5} />} title="No Purge History">Purge history for this service will appear here.</EmptyState>}
          columns={[
            { id: "what", header: "What", cell: (p) => <span className="font-mono">{purgeText(p)}</span> },
            { id: "by", header: "Who", cell: (p) => p.actor },
            { id: "at", header: "When", sort: (p) => p.at, cell: (p) => <span className="text-muted">{when(p.at)}</span> },
          ]}
        />
      </div>
      <OrderSheet open={order} onOpenChange={setOrder} title="Cache Order" description="Where a request looks for an answer before it reaches the service." stages={CACHE_ORDER} />
    </div>
  );
}
