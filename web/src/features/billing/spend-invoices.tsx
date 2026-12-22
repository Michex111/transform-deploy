import { LoadErrorCard } from "@/components/app/load-error";
import { Download, Receipt } from "lucide-react";
import { useEffect, useState } from "react";
import { useBilling, useInvoices, useSetSpend, useSpend } from "@/api/billing";
import type { Invoice } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { Pill } from "@/components/app/pill";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { DataTable } from "@/components/ui/data-table";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { problem } from "@/features/service-settings/frame";
import { TeamPage } from "@/features/team/page";
import { when } from "@/lib/format";
import { money } from "@/lib/webhooks";

const ALERTS = [50, 75, 100];

function SpendBody({ org, owner }: { org: string; owner: boolean }) {
  const billing = useBilling(org).data;
  const q = useSpend(org);
  const set = useSetSpend(org);
  const s = q.data;
  const free = billing?.plan === "hobby";
  const [limited, setLimited] = useState(false);
  const [dollars, setDollars] = useState("");
  const [alerts, setAlerts] = useState<number[]>([]);
  const [pause, setPause] = useState(false);
  useEffect(() => {
    if (!s) return;
    setLimited(s.limit_cents !== null);
    setDollars(s.limit_cents === null ? "" : String(s.limit_cents / 100));
    setAlerts(s.alerts);
    setPause(s.pause_at_limit);
  }, [s]);
  if (q.isLoadingError) return <LoadErrorCard query={q} what="spend settings" />;
  if (!s || !billing) return <Skeleton className="h-64" />;
  const cents = limited ? Math.round(Number(dollars) * 100) : null;
  const bad = limited && (!Number.isFinite(cents) || cents! < 100) ? "The limit is at least $1." : undefined;
  const dirty = (cents ?? null) !== s.limit_cents || pause !== s.pause_at_limit || alerts.join() !== s.alerts.join();
  const off = !owner || free;
  return (
    <>
      {free && <UpsellBanner><b>Spend management is part of Pro.</b> <span className="text-muted">Hobby has no paid usage, so there is nothing to limit.</span></UpsellBanner>}
      <FormCard title="Monthly spend limit" description={`Usage beyond your plan this month: ${money(s.spent_cents)}.`}
        help={free ? "Upgrade to set a limit." : owner ? undefined : "Only an owner can change the limit."}
        action={{ label: "Save", disabled: off || !dirty || !!bad, pending: set.isPending, onClick: () => set.mutate({ limit_cents: cents, alerts, pause_at_limit: limited && pause }, { onSuccess: () => toast.success("Spend limit saved"), onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
        <div className="grid gap-4">
          <label className="flex items-center gap-2"><input type="checkbox" disabled={off} checked={!limited} onChange={(e) => setLimited(!e.target.checked)} /> No limit</label>
          {limited && <Input aria-label="Limit in dollars" type="number" min={1} step={1} left="$" value={dollars} readOnly={off} onChange={(e) => setDollars(e.target.value)} wrapperClassName="max-w-40" />}
          {bad && <p role="alert" className="text-red">{bad}</p>}
          <fieldset>
            <legend className="mb-1.5 font-medium">Notify me at</legend>
            <div className="flex gap-4">
              {ALERTS.map((a) => <label key={a} className="flex items-center gap-2"><input type="checkbox" disabled={off || !limited} checked={alerts.includes(a)} onChange={(e) => setAlerts(e.target.checked ? [...alerts, a].sort((x, y) => x - y) : alerts.filter((x) => x !== a))} /> {a}%</label>)}
            </div>
          </fieldset>
          <div className="flex items-center justify-between gap-4">
            <div><div className="font-medium">Pause projects when the limit is reached</div><div className="text-muted">Services stop serving until the next month or until you raise the limit.</div></div>
            <Switch label="Pause projects at the limit" checked={limited && pause} disabled={off || !limited} onChange={setPause} />
          </div>
        </div>
      </FormCard>
    </>
  );
}
export function SpendPage() {
  return <TeamPage title="Spend Management" description="Cap what usage beyond your plan can cost.">{(c) => <SpendBody org={c.org} owner={c.owner} />}</TeamPage>;
}

const STATUS = { paid: "Paid", open: "Open", void: "Void" } as const;
function InvoicesBody({ org }: { org: string }) {
  const q = useInvoices(org);
  return (
    <DataTable query={q} what="invoices"
      rows={q.data ?? []}
      getKey={(i) => i.id}
      loading={q.isLoading}
      empty={<EmptyState icon={<Receipt strokeWidth={1.5} />} title="No invoices yet">Invoices appear here after your first payment.</EmptyState>}
      columns={[
        { id: "date", header: "Date", sort: (i: Invoice) => i.date, cell: (i: Invoice) => when(i.date) },
        { id: "number", header: "Number", cell: (i: Invoice) => <span className="font-mono text-[13px]">{i.number}</span> },
        { id: "amount", header: "Amount", sort: (i: Invoice) => i.amount_cents, className: "text-right", cell: (i: Invoice) => <span className="num">{money(i.amount_cents)}</span> },
        { id: "status", header: "Status", cell: (i: Invoice) => <Pill className={i.status === "paid" ? "text-teal" : i.status === "open" ? "text-amber" : "text-muted"}>{STATUS[i.status]}</Pill> },
        { id: "pdf", header: "", className: "w-12", cell: (i: Invoice) => <a href={i.pdf_url} download aria-label={`Download ${i.number}`} className="inline-flex size-8 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"><Download className="size-4" strokeWidth={1.5} /></a> },
      ]}
    />
  );
}
export function InvoicesPage() {
  return <TeamPage title="Invoices" description="Every charge, with a PDF for your records.">{(c) => <InvoicesBody org={c.org} />}</TeamPage>;
}
