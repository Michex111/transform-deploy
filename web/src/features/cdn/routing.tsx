import { LoadErrorCard } from "@/components/app/load-error";
import { ArrowDown, ArrowUp, Filter, ListOrdered, MoreHorizontal, Plus, Route, Search } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { useRouteHistory, useRouteMutations, useRoutes } from "@/api/cdn";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { describeGroups } from "@/lib/conditions";
import { ROUTE_ATTRS, ROUTE_TYPES, ROUTING_ORDER, describeActions, routeActionLabel, routeError, type RoutingRule } from "@/lib/cdn";
import { when } from "@/lib/format";
import { OrderSheet, RouteTabs, useCdn, type Cdn } from "./shared";

const TABS = [{ value: "rules", label: "Rules", sub: "routing" }, { value: "history", label: "History", sub: "routing/history" }];
const ALL = "all";

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function RuleRow({ cdn, r, i, n, ids, filtered }: { cdn: Cdn; r: RoutingRule; i: number; n: number; ids: string[]; filtered: boolean }) {
  const m = useRouteMutations(cdn.org, cdn.se);
  const [del, setDel] = useState(false);
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : "Could not change the rule");
  const move = (d: number) => {
    const next = [...ids];
    const [x] = next.splice(i, 1);
    next.splice(i + d, 0, x!);
    m.reorder.mutate(next, { onError: fail });
  };
  return (
    <li className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-0">
      <div className="flex flex-col">
        <button aria-label={`Move ${r.name} up`} disabled={filtered || i === 0 || !cdn.canEdit || m.reorder.isPending} onClick={() => move(-1)} className="text-muted hover:text-fg disabled:opacity-30"><ArrowUp className="size-3.5" strokeWidth={1.5} /></button>
        <button aria-label={`Move ${r.name} down`} disabled={filtered || i === n - 1 || !cdn.canEdit || m.reorder.isPending} onClick={() => move(1)} className="text-muted hover:text-fg disabled:opacity-30"><ArrowDown className="size-3.5" strokeWidth={1.5} /></button>
      </div>
      <div className="min-w-0 flex-1">
        <div className="font-medium">{r.name}</div>
        <div className="truncate text-[13px] text-muted">{r.description || describeGroups(r.conditions, ROUTE_ATTRS)}</div>
        <div className="truncate text-[13px] text-muted">{describeActions(r.actions)}</div>
      </div>
      <div className="hidden gap-1 sm:flex">{[...new Set(r.actions.map((a) => routeActionLabel(a.action)))].map((l) => <Pill key={l}>{l}</Pill>)}</div>
      <Switch label={`Enable ${r.name}`} checked={r.enabled} disabled={!cdn.canEdit} onChange={(v) => m.update.mutate({ ...r, enabled: v }, { onError: fail })} />
      <Menu>
        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${r.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent>
          <MenuItem disabled={!cdn.canEdit} onSelect={() => cdn.go(`routing/${r.id}`)}>Edit</MenuItem>
          <MenuItem disabled={!cdn.canEdit} onSelect={() => { const { id: _id, ...rest } = r; m.create.mutate({ ...rest, name: `${r.name} (copy)` }, { onError: fail }); }}>Duplicate</MenuItem>
          <MenuItem disabled={!cdn.canEdit} className="text-red" onSelect={() => setDel(true)}>Delete</MenuItem>
        </MenuContent>
      </Menu>
      <ConfirmDialog open={del} onOpenChange={setDel} title="Delete routing rule?" description={`“${r.name}” stops applying at once.`} confirmLabel="Delete" tone="danger" onConfirm={() => m.remove.mutateAsync(r.id).then(() => toast.success("Rule deleted"))} />
    </li>
  );
}

export function CdnRouting() {
  const cdn = useCdn();
  const q = useRoutes(cdn.org, cdn.se);
  const m = useRouteMutations(cdn.org, cdn.se);
  const [order, setOrder] = useState(false);
  const [text, setText] = useState("");
  const file = useRef<HTMLInputElement>(null);
  const all = q.data?.items ?? [];
  const limit = q.data?.limit ?? cdn.limits?.routing_rules ?? 0;
  const type = typeof cdn.search.type === "string" ? cdn.search.type : ALL;
  const acts = ROUTE_TYPES.find((t) => t.value === type)?.actions;
  const needle = text.trim().toLowerCase();
  const shown = all.filter((r) => (!acts || r.actions.some((a) => acts.includes(a.action))) && (!needle || `${r.name} ${r.description} ${describeGroups(r.conditions, ROUTE_ATTRS)}`.toLowerCase().includes(needle)));
  const importJson = async (f: File) => {
    try {
      const parsed = JSON.parse(await f.text()) as Partial<RoutingRule>[];
      if (!Array.isArray(parsed)) throw new Error("The file should hold a list of rules.");
      const rules = parsed.map((r) => ({ name: String(r.name ?? ""), description: String(r.description ?? ""), enabled: r.enabled !== false, conditions: r.conditions ?? [], case_sensitive: !!r.case_sensitive, actions: r.actions ?? [] }));
      for (const r of rules) {
        const e = routeError(r);
        if (e) throw new Error(`${r.name || "A rule"}: ${e}`);
      }
      for (const r of rules) await m.create.mutateAsync(r);
      toast.success(`Imported ${rules.length} rule${rules.length === 1 ? "" : "s"}`);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not read that file");
    }
  };
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Routing Rules" description="Rewrite, redirect, and change headers at the edge, without a new deployment." />
      <RouteTabs cdn={cdn} label="Routing pages" tabs={TABS} active="rules" />
      <div className="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-md bg-surface px-4 py-3 shadow-card">
        <Button variant="secondary" onClick={() => setOrder(true)}><ListOrdered strokeWidth={1.5} /> View Routing Order</Button>
        <span className="num text-muted">Routes usage: {all.length} of {limit}</span>
      </div>
      <div className="mt-4 flex flex-wrap items-center gap-2">
        <Select label="Filter by type" icon={<Filter className="size-4" strokeWidth={1.5} />} value={type} onChange={(v) => cdn.set({ type: v === ALL ? undefined : v })} options={[{ value: ALL, label: "All types" }, ...ROUTE_TYPES.map((t) => ({ value: t.value, label: t.label }))]} className="w-44 justify-between" />
        <Input aria-label="Search routes" placeholder="Search by name, description, or path…" left={<Search className="size-4 text-muted" strokeWidth={1.5} />} value={text} onChange={(e) => setText(e.target.value)} wrapperClassName="min-w-60 flex-1" />
        <Button variant="primary" disabled={!cdn.canEdit || !q.isSuccess || all.length >= limit} onClick={() => cdn.go("routing/new")}><Plus strokeWidth={1.5} /> Create Route</Button>
        <Menu>
          <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More routing actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
          <MenuContent>
            <MenuItem onSelect={() => download("routing-rules.json", JSON.stringify(all.map(({ id: _id, ...r }) => r), null, 2))}>Export JSON</MenuItem>
            <MenuItem disabled={!cdn.canEdit} onSelect={() => file.current?.click()}>Import JSON</MenuItem>
          </MenuContent>
        </Menu>
        <input ref={file} type="file" accept="application/json,.json" aria-label="Import routes file" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) void importJson(f); e.target.value = ""; }} />
      </div>
      <Card className="mt-3">
        {q.isLoadingError ? <LoadErrorCard query={q} what="routing rules" /> : q.isLoading ? (
          <Skeleton className="m-4 h-24" />
        ) : all.length === 0 ? (
          <EmptyState icon={<Route strokeWidth={1.5} />} title="No Routing Rules Yet">Create a rule to rewrite or redirect requests, or to set headers.</EmptyState>
        ) : shown.length === 0 ? (
          <p className="p-6 text-center text-muted">No rules match.</p>
        ) : (
          <ul>{shown.map((r, i) => <RuleRow key={r.id} cdn={cdn} r={r} i={i} n={shown.length} ids={all.map((x) => x.id)} filtered={shown.length !== all.length} />)}</ul>
        )}
      </Card>
      <OrderSheet open={order} onOpenChange={setOrder} title="Routing Order" description="Every request passes these stages in order. The first one that answers ends it." stages={ROUTING_ORDER} />
    </div>
  );
}

export function CdnRoutingHistory() {
  const cdn = useCdn();
  const q = useRouteHistory(cdn.org, cdn.se);
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Routing Rules" description="Rewrite, redirect, and change headers at the edge, without a new deployment." />
      <RouteTabs cdn={cdn} label="Routing pages" tabs={TABS} active="history" />
      <div className="mt-4">
        <DataTable query={q} what="the rule history"
          rows={q.data ?? []}
          getKey={(h) => h.id}
          loading={q.isLoading}
          empty={<EmptyState icon={<Route strokeWidth={1.5} />} title="No history yet">Changes to routing rules will be listed here.</EmptyState>}
          columns={[
            { id: "text", header: "Change", cell: (h) => h.text },
            { id: "by", header: "Who", cell: (h) => h.actor },
            { id: "at", header: "When", sort: (h) => h.at, cell: (h) => <span className="text-muted">{when(h.at)}</span> },
          ]}
        />
      </div>
    </div>
  );
}
