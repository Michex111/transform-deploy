import { toastError } from "@/lib/toast-error";
import { Bell, MoreHorizontal, Plus } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useAlertMutations, useAlerts } from "@/api/observability";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { when } from "@/lib/format";
import { AGG_LABELS, DIMENSIONS, QUERY_METRICS, describeQuery, metricOf, parseFilter, type AlertRule } from "@/lib/observability";
import { useObsScope } from "./shared";

const WINDOWS = [5, 15, 30, 60, 180, 1440];
const winLabel = (m: number) => (m >= 1440 ? "24 hours" : m >= 60 ? `${m / 60} hours` : `${m} minutes`);
const STATE: Record<AlertRule["state"], { label: string; cls: string }> = { ok: { label: "OK", cls: "text-teal" }, firing: { label: "Firing", cls: "text-red" }, disabled: { label: "Disabled", cls: "text-muted" } };

function CreateAlert({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const s = useObsScope();
  const m = useAlertMutations(s.org);
  const [name, setName] = useState("");
  const [metric, setMetric] = useState("errors");
  const [agg, setAgg] = useState("sum");
  const [filter, setFilter] = useState("");
  const [win, setWin] = useState(15);
  const [op, setOp] = useState<"gt" | "lt">("gt");
  const [threshold, setThreshold] = useState("");
  const mm = metricOf(metric);
  const parsed = parseFilter(filter);
  const error = !name.trim() ? "Give the alert a name." : "error" in parsed ? parsed.error : threshold.trim() === "" || !Number.isFinite(Number(threshold)) ? "Set a number to compare against." : undefined;
  const submit = () =>
    m.create.mutate(
      { name: name.trim(), query: { metric, agg: mm.aggs.includes(agg) ? agg : mm.aggs[0]!, by: [], filter: "groups" in parsed ? parsed.groups : [], service_env: s.se }, window_min: win, op, threshold: Number(threshold) },
      { onSuccess: (a) => { toast.success(a.state === "firing" ? `“${a.name}” is firing right now` : `Alert “${a.name}” created`); onOpenChange(false); setName(""); setThreshold(""); setFilter(""); }, onError: (e) => toast.error(e.message) },
    );
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Create Alert" description={s.scope === "service" ? "Watches this service." : "Watches every service in the organization."} footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" disabled={!!error || m.create.isPending} onClick={submit}>Create Alert</Button></>}>
      <div className="grid gap-4 py-2">
        <Field label="Name"><Input aria-label="Name" value={name} onChange={(e) => setName(e.target.value)} placeholder="High 5xx count" maxLength={64} /></Field>
        <Field label="Metric">
          <div className="flex gap-2">
            <Select label="Metric" value={metric} onChange={(v) => { setMetric(v); setAgg(metricOf(v).aggs[0]!); }} options={QUERY_METRICS.map((x) => ({ value: x.id, label: x.label }))} className="min-w-52 justify-between" />
            {mm.aggs.length > 1 && <Select label="Aggregation" value={agg} onChange={setAgg} options={mm.aggs.map((a) => ({ value: a, label: AGG_LABELS[a] ?? a }))} className="min-w-28 justify-between" />}
          </div>
        </Field>
        <Field label="Only count requests where" hint={`Optional. Like status:500 route:/v1/orders. You can use ${DIMENSIONS.slice(0, 4).map((d) => d.id).join(", ")}…`}>
          <Input aria-label="Filter" className="font-mono" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="status:500" />
        </Field>
        <Field label="Alert when">
          <div className="flex flex-wrap items-center gap-2">
            <Select label="Condition" value={op} onChange={setOp} options={[{ value: "gt", label: "Is above" }, { value: "lt", label: "Is below" }]} className="min-w-32 justify-between" />
            <Input aria-label="Threshold" inputMode="decimal" value={threshold} onChange={(e) => setThreshold(e.target.value)} placeholder="100" wrapperClassName="w-32" />
            <span className="text-muted">over the last</span>
            <Select label="Window" value={String(win)} onChange={(v) => setWin(Number(v))} options={WINDOWS.map((w) => ({ value: String(w), label: winLabel(w) }))} className="min-w-32 justify-between" />
          </div>
        </Field>
        <Field label="Notify"><p className="text-muted">In the notifications bell, for everyone in the organization.</p></Field>
        {error && <p className="text-[13px] text-muted">{error}</p>}
      </div>
    </Sheet>
  );
}

export function AlertsPage() {
  const s = useObsScope();
  const q = useAlerts(s.org);
  const m = useAlertMutations(s.org);
  const [creating, setCreating] = useState(s.search.new === "1" || s.search.new === 1); // the firewall page links here to make one
  const [deleting, setDeleting] = useState<AlertRule>();
  const none = !!s.limits && s.limits.alerts === 0;
  const items = (q.data ?? []).filter((a) => !s.se || a.query.service_env === s.se || !a.query.service_env);
  const add = <Button variant="primary" disabled={none} onClick={() => setCreating(true)}><Plus strokeWidth={1.5} /> Create Alert</Button>;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Alerts" description="Get notified about error and usage spikes, or alert on any query." actions={add} />
      {!q.isLoading && !q.isLoadingError && items.length === 0 ? (
        <div className="rounded-md bg-surface shadow-card"><EmptyState icon={<Bell strokeWidth={1.5} />} title="Get Alerts for Your Projects" action={add}>{none ? "Alerts are part of Observability Plus." : "Get notified about error and usage spikes, or alert on any query."}</EmptyState></div>
      ) : (
        <DataTable query={q} what="alerts"
          rows={items}
          getKey={(a) => a.id}
          loading={q.isLoading}
          columns={[
            { id: "name", header: "Name", cell: (a) => <span className="font-medium">{a.name}</span>, sort: (a) => a.name },
            { id: "rule", header: "Condition", cell: (a) => <span className="text-muted">{describeQuery({ ...a.query, by: [] })} {a.op === "gt" ? ">" : "<"} {a.threshold} over {winLabel(a.window_min)}</span> },
            { id: "state", header: "State", cell: (a) => <Pill className={STATE[a.state].cls}>{STATE[a.state].label}</Pill>, sort: (a) => a.state },
            { id: "fired", header: "Last fired", cell: (a) => <span className="text-muted">{a.last_fired_at ? when(a.last_fired_at) : "Never"}</span> },
            {
              id: "menu",
              header: "",
              className: "w-12",
              cell: (a) => (
                <Menu>
                  <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${a.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                  <MenuContent>
                    <MenuItem onSelect={() => m.toggle.mutate({ id: a.id, enabled: !a.enabled }, { onError: toastError })}>{a.enabled ? "Disable" : "Enable"}</MenuItem>
                    <MenuItem className="text-red" onSelect={() => setDeleting(a)}>Delete</MenuItem>
                  </MenuContent>
                </Menu>
              ),
            },
          ]}
        />
      )}
      <CreateAlert open={creating} onOpenChange={setCreating} />
      <ConfirmDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(undefined)} title="Delete alert?" description={`“${deleting?.name}” will stop watching. This cannot be undone.`} confirmLabel="Delete" tone="danger" onConfirm={() => m.remove.mutateAsync(deleting!.id)} />
    </div>
  );
}
