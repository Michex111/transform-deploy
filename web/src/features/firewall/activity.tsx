import { toastError } from "@/lib/toast-error";
import { LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { ShieldQuestion, Settings2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useFwAudit, useFwBots, useFwTraffic, usePersistentActions } from "@/api/firewall";
import { Avatar } from "@/components/app/avatar";
import { ChartCard } from "@/components/app/chart-card";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { PillCell, ResourceTable } from "@/components/app/resource-table";
import { TopNCard, type RowAction } from "@/components/app/top-n-card";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { ListFilter, MoreHorizontal, X } from "lucide-react";
import { when, number } from "@/lib/format";
import { AUDIT_KINDS, FW_ACTIONS_SERIES, FW_FILTER_DIMS, decodeFwFilters, encodeFwFilters, fwFilterLabel, type FwFilter, type FwFilterDim, type PersistentAction } from "@/lib/firewall";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { paths } from "@/lib/paths";
import { FwHeader, FwRange, useFw } from "./shared";
import { BOT_LABEL } from "./overview";

const axisOf = (fw: ReturnType<typeof useFw>) => ({ startLabel: fw.range.value === "custom" ? "Start" : `${fw.range.value} ago`, withDate: ["24h", "3d", "7d", "14d", "30d"].includes(fw.range.value) });

// -- Audit Log -----------------------------------------------------------------------------------------------------------------
export function FirewallAudit() {
  const fw = useFw();
  const kind = typeof fw.search.kind === "string" ? fw.search.kind : undefined;
  const q = useFwAudit(fw.org, fw.se, fw.range, kind);
  const items = q.data ?? [];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Audit Log" description="Who changed the firewall, and what." />
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <Select label="Event type" value={kind ?? "all"} onChange={(v) => fw.set({ kind: v === "all" ? undefined : v })} options={[{ value: "all", label: "All Events" }, ...AUDIT_KINDS]} className="min-w-40 justify-between" />
        <FwRange fw={fw} />
      </div>
      <Card>
        {q.isLoadingError ? <LoadErrorCard query={q} what="firewall activity" /> : q.isLoading ? (
          <Skeleton className="h-40" />
        ) : items.length === 0 ? (
          <EmptyState icon={<ShieldQuestion strokeWidth={1.5} />} title="No firewall activity in this period">Changes to rules, IP blocks and Attack Mode show up here.</EmptyState>
        ) : (
          <ul>
            {items.map((e) => (
              <li key={e.id} className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-0">
                <Avatar name={e.actor} size={24} />
                <span className="min-w-0 flex-1">{e.text}</span>
                <span className="shrink-0 text-muted">{when(e.at)}</span>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </div>
  );
}

// -- Traffic ---------------------------------------------------------------------------------------------------------------------
const CARDS: { group: string; title: string; attr?: string }[] = [
  { group: "ip", title: "Top IPs", attr: "ip" },
  { group: "as_name", title: "Top AS Names" },
  { group: "ua", title: "Top User Agents", attr: "ua" },
  { group: "path", title: "Top Request Paths", attr: "path" },
  { group: "rule", title: "Rules" },
  { group: "host", title: "Top Hosts", attr: "host" },
];

function TrafficCard({ fw, spec, actions, filter, onFilter }: { fw: ReturnType<typeof useFw>; spec: (typeof CARDS)[number]; actions: string[]; filter: string; onFilter: (f: FwFilter) => void }) {
  const t = useFwTraffic(fw.org, fw.se, fw.range, spec.group, actions, filter);
  const rows = (t.data?.groups ?? []).map((g) => ({ key: g.key, label: g.key, count: g.count, series: g.series }));
  const menu = (r: { label: string }): RowAction[] => [
    ...(spec.attr ? [{ label: "Add rule for this value", onSelect: () => fw.go("rules", { rule: "new", attr: spec.attr!, value: r.label }) }] : []),
    ...(spec.group === "ip" ? [{ label: "Block this IP", onSelect: () => fw.go("rules", { ip: "new", value: r.label }) }] : []),
    ...(FW_FILTER_DIMS.some((d) => d.value === spec.group) ? [{ label: "Filter by this value", onSelect: () => onFilter({ dim: spec.group as FwFilterDim, value: r.label }) }] : []),
    { label: "Copy value", onSelect: () => void copyToast(r.label) },
  ];
  return <TopNCard title={spec.title} rows={rows} actions={menu} empty={t.isLoading ? "Loading…" : t.isLoadingError ? "Couldn't load this. Reload the page to try again." : "No traffic in this time range"} />;
}

/** "Add Filter": pick what to narrow by and the value it must have. */
function AddFilter({ onAdd }: { onAdd: (f: FwFilter) => void }) {
  const [open, setOpen] = useState(false);
  const [dim, setDim] = useState<FwFilterDim>("ip");
  const [value, setValue] = useState("");
  const add = () => {
    if (!value.trim()) return;
    onAdd({ dim, value: value.trim() });
    setValue("");
    setOpen(false);
  };
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild><Button variant="secondary" size="sm"><ListFilter strokeWidth={1.5} /> Add Filter</Button></PopoverTrigger>
      <PopoverContent className="grid w-72 gap-3 p-3">
        <Select label="Filter by" value={dim} onChange={(v) => setDim(v as FwFilterDim)} options={FW_FILTER_DIMS.map((d) => ({ value: d.value, label: d.label }))} className="w-full justify-between" />
        <Input aria-label="Value" placeholder={dim === "ip" ? "203.0.113.7" : dim === "country" ? "US" : "Value"} className="font-mono" value={value} onChange={(e) => setValue(e.target.value)} onKeyDown={(e) => e.key === "Enter" && add()} />
        <div className="flex justify-end"><Button variant="primary" size="sm" disabled={!value.trim()} onClick={add}>Apply</Button></div>
      </PopoverContent>
    </Popover>
  );
}

export function FirewallTraffic() {
  const fw = useFw();
  const only = typeof fw.search.action === "string" ? fw.search.action.split(",") : [];
  const filters = decodeFwFilters(typeof fw.search.filter === "string" ? fw.search.filter : undefined);
  const filter = encodeFwFilters(filters) ?? "";
  const setFilters = (fs: FwFilter[]) => fw.set({ filter: encodeFwFilters(fs) });
  const addFilter = (f: FwFilter) => !filters.some((x) => x.dim === f.dim && x.value === f.value) && setFilters([...filters.filter((x) => x.dim !== f.dim), f]);
  const all = useFwTraffic(fw.org, fw.se, fw.range, "ip", [], filter);
  const toggle = (k: string) => fw.set({ action: (only.includes(k) ? only.filter((x) => x !== k) : [...only, k]).join(",") || undefined });
  return (
    <div className="mx-auto max-w-6xl p-6">
      <FwHeader fw={fw} title="Traffic" extra={<><FwRange fw={fw} /><Button variant="secondary" onClick={() => void fw.router.history.push(paths.logs(fw.org, fw.projectId, fw.se))}>View logs</Button></>} />
      <div role="group" aria-label="Filters" className="mb-4 flex flex-wrap items-center gap-2">
        <AddFilter onAdd={addFilter} />
        {filters.map((f) => (
          <button key={`${f.dim}:${f.value}`} aria-label={`Remove filter ${fwFilterLabel(f.dim)}: ${f.value}`} onClick={() => setFilters(filters.filter((x) => x !== f))} className="inline-flex h-7 items-center gap-1.5 rounded-full bg-surface px-2.5 text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover">
            <span className="text-muted">{fwFilterLabel(f.dim)}</span> <span className="max-w-48 truncate font-mono">{f.value}</span> <X className="size-3.5 text-muted" strokeWidth={1.5} />
          </button>
        ))}
        {filters.length > 0 && <Button variant="ghost" size="sm" onClick={() => setFilters([])}>Clear all</Button>}
      </div>
      {all.isLoadingError ? <LoadErrorCard query={all} what="traffic" /> : all.isLoading ? (
        <Skeleton className="h-60" />
      ) : (
        <ChartCard title="Traffic by action" legend expandable data={(all.data?.series ?? []) as unknown as Record<string, number>[]} series={FW_ACTIONS_SERIES.map((s) => ({ key: s.key, label: s.label, color: s.color, value: number(all.data?.totals[s.key] ?? 0) }))} yFormat={(n) => number(n)} {...axisOf(fw)} />
      )}
      <div role="group" aria-label="Show actions" className="my-4 flex flex-wrap gap-2">
        <span className="flex h-8 items-center text-muted">Show:</span>
        {FW_ACTIONS_SERIES.map((s) => (
          <button key={s.key} aria-pressed={only.includes(s.key)} onClick={() => toggle(s.key)} className={`h-8 rounded-md px-3 text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)] ${only.includes(s.key) ? "bg-active font-medium" : "text-muted hover:bg-hover"}`}>{s.label}</button>
        ))}
      </div>
      <div className="grid gap-4 md:grid-cols-2">{CARDS.map((c) => <TrafficCard key={c.group} fw={fw} spec={c} actions={only} filter={filter} onFilter={addFilter} />)}</div>
    </div>
  );
}

// -- Bot Management ----------------------------------------------------------------------------------------------------------------
function ConfigureBots({ fw, open, onOpenChange }: { fw: ReturnType<typeof useFw>; open: boolean; onOpenChange: (o: boolean) => void }) {
  const b = fw.draft?.bots;
  const [protection, setProtection] = useState(b?.protection ?? "off");
  const [ai, setAi] = useState(b?.ai ?? "allow");
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Configure Bot Management" description="Changes are staged until you publish." footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" onClick={() => void fw.stage((c) => ({ ...c, bots: { protection, ai } })).then((ok) => ok && onOpenChange(false))}>Save</Button></>}>
      <div className="grid gap-5 py-2">
        <div>
          <div className="mb-1 font-medium">Bot Protection</div>
          <p className="mb-2 text-muted">What to do with bots that do not identify as a known, verified one.</p>
          <Select label="Bot Protection" value={protection} onChange={setProtection} options={[{ value: "off", label: "Off" }, { value: "log", label: "Log" }, { value: "challenge", label: "Challenge" }]} className="w-48 justify-between" />
        </div>
        <div>
          <div className="mb-1 font-medium">AI Bots</div>
          <p className="mb-2 text-muted">Crawlers that collect content for AI models.</p>
          <Select label="AI Bots" value={ai} onChange={setAi} options={[{ value: "allow", label: "Allow" }, { value: "log", label: "Log" }, { value: "deny", label: "Deny" }]} className="w-48 justify-between" />
        </div>
      </div>
    </Sheet>
  );
}

export function FirewallBots() {
  const fw = useFw();
  const q = useFwBots(fw.org, fw.se, fw.range);
  const [cfg, setCfg] = useState(false);
  const d = q.data;
  const pct = d && d.total ? (d.bot_requests / d.total) * 100 : 0;
  const botRules = (fw.draft?.rules ?? []).filter((r) => r.conditions.some((g) => g.some((c) => c.attr === "bot_name" || c.attr === "bot_category"))).length;
  const list = (title: string, rows: NonNullable<typeof d>["verified"]) => (
    <TopNCard title={title} rows={rows.map((r) => ({ key: r.name, label: r.name, count: r.count, series: r.series }))} actions={(r) => [{ label: `Add rule for ${r.label}`, onSelect: () => fw.go("rules", { rule: "new", attr: "bot_name", value: r.label }) }]} empty="No bots in this time range" />
  );
  return (
    <div className="mx-auto max-w-6xl p-6">
      <FwHeader fw={fw} title="Bot Management" description="Which of your traffic is automated, and what the firewall does about it." add={false} extra={<><FwRange fw={fw} /><Button variant="primary" onClick={() => fw.go("rules", { rule: "new", attr: "bot_category" })}>Add Rule</Button><Button variant="secondary" onClick={() => setCfg(true)}><Settings2 strokeWidth={1.5} /> Configure</Button></>} />
      {q.isLoadingError ? <LoadErrorCard query={q} what="bot traffic" /> : q.isLoading ? (
        <Skeleton className="h-60" />
      ) : (
        <Card role="region" aria-label="Total Bot Traffic" className="mb-4">
          <CardHeader><CardTitle>Total Bot Traffic</CardTitle><span className="num text-2xl font-semibold">{pct.toFixed(1)}%</span></CardHeader>
          <div className="px-4 pb-4">
            <ChartCard title="Bot requests" data={(d?.series ?? []).map((s) => ({ t: s.t, bots: s.bots }))} series={[{ key: "bots", label: "Bots", color: "var(--ds-amber-700)", value: number(d?.bot_requests ?? 0) }]} yFormat={(n) => number(n)} {...axisOf(fw)} />
          </div>
          <div className="grid gap-2 border-t border-line p-3 sm:grid-cols-2 lg:grid-cols-4">
            {[["Bot Protection", BOT_LABEL[fw.draft?.bots.protection ?? "off"]], ["AI Bots", (fw.draft?.bots.ai ?? "allow")[0]!.toUpperCase() + (fw.draft?.bots.ai ?? "allow").slice(1)], ["Rules", botRules ? String(botRules) : "None"]].map(([k, v]) => (
              <button key={k} onClick={() => setCfg(true)} className="flex h-12 items-center justify-between rounded-md px-3 text-left shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover"><span>{k}</span><span className="text-muted">{v}</span></button>
            ))}
          </div>
        </Card>
      )}
      <div className="grid gap-4 md:grid-cols-2">
        {list("Verified Bot Traffic", d?.verified ?? [])}
        {list("Unknown Bot Traffic", d?.unknown ?? [])}
      </div>
      {cfg && <ConfigureBots key={`${fw.draft?.bots.protection}${fw.draft?.bots.ai}`} fw={fw} open onOpenChange={setCfg} />}
    </div>
  );
}

// -- Persistent Actions ------------------------------------------------------------------------------------------------------------
export function FirewallPersistent() {
  const fw = useFw();
  const q = usePersistentActions(fw.org, fw.se, fw.range);
  const [type, setType] = useState("all");
  const [action, setAction] = useState("all");
  const rows = (q.data ?? []).filter((a) => (type === "all" || a.type === type) && (action === "all" || a.action === action));
  const rowActions = (a: PersistentAction) => (
    <Menu>
      <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${a.ip}`} disabled={!fw.canEdit}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
      <MenuContent><MenuItem className="text-red" onSelect={() => fw.m.removePersistent.mutate(a.id, { onSuccess: () => toast.success("Removed"), onError: toastError })}>Remove</MenuItem></MenuContent>
    </Menu>
  );
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Persistent Actions" description="Clients the firewall keeps denying or challenging for a while after they broke a rule." />
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <div className="flex gap-2">
          <Select label="Type" value={type} onChange={setType} options={[{ value: "all", label: "All Types" }, { value: "rate_limit", label: "Rate limit" }, { value: "rule", label: "Rule" }]} className="min-w-36 justify-between" />
          <Select label="Action" value={action} onChange={setAction} options={[{ value: "all", label: "All Actions" }, { value: "deny", label: "Deny" }, { value: "challenge", label: "Challenge" }]} className="min-w-36 justify-between" />
        </div>
        <FwRange fw={fw} />
      </div>
      <ResourceTable query={q} what="persistent actions"
        rows={rows}
        getKey={(a) => a.id}
        loading={q.isLoading}
        search={{ placeholder: "Search by IP or hostname", text: (a) => `${a.ip} ${a.host}` }}
        empty={<EmptyState icon={<ShieldQuestion strokeWidth={1.5} />} title="No persistent actions">Nothing has been persistently denied or challenged in this time range.</EmptyState>}
        columns={[
          { id: "type", header: "Type", cell: (a) => <span>{a.type === "rate_limit" ? "Rate limit" : "Rule"}</span>, sort: (a) => a.type },
          { id: "action", header: "Action", cell: (a) => <Pill>{a.action === "deny" ? "Deny" : "Challenge"}</Pill>, sort: (a) => a.action },
          { id: "host", header: "Hostname", cell: (a) => <span className="font-mono">{a.host}</span>, sort: (a) => a.host },
          { id: "ip", header: "IP Address", cell: (a) => <span className="font-mono">{a.ip}</span>, sort: (a) => a.ip },
          { id: "start", header: "Start", cell: (a) => <span className="text-muted">{when(a.start)}</span>, sort: (a) => a.start },
          { id: "end", header: "End", cell: (a) => <span className="text-muted">{when(a.end)}</span>, sort: (a) => a.end },
          { id: "requests", header: "Requests", cell: (a) => <PillCell value={number(a.requests)} />, sort: (a) => a.requests },
          { id: "menu", header: "", className: "w-12", cell: rowActions },
        ]}
      />
      <p className="mt-3 text-[13px] text-muted">Looking for the rules that cause these? <NavLink href={`${fw.base}/rules`} className="underline">Open Rules</NavLink>.</p>
    </div>
  );
}
