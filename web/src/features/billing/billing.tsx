import { paths } from "@/lib/paths";
import { NavLink } from "@/components/app/nav-link";
import { LoadErrorCard } from "@/components/app/load-error";
import { useSearch } from "@tanstack/react-router";
import { CreditCard } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { usePlans } from "@/api/org";
import { useBilling, useBillingMutations } from "@/api/billing";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { problem } from "@/features/service-settings/frame";
import { binarySize, when } from "@/lib/format";
import { cn } from "@/lib/cn";
import { money } from "@/lib/webhooks";
import { TeamPage, useGoto } from "@/features/team/page";

type Interval = "month" | "year";

/** The bullet points of a plan card, from its limits. */
function bullets(l: NonNullable<ReturnType<typeof usePlans>["data"]>[number]["limits"]) {
  const n = (v: number, one: string) => (v < 0 ? `Unlimited ${one}s` : `${v} ${one}${v === 1 ? "" : "s"}`);
  return [n(l.max_services, "service"), n(l.max_domains, "custom domain"), `${binarySize(l.disk_max_gb * 2 ** 30)} per disk`, `${l.log_retention_days}-day logs`, l.shell ? "Shell access" : "No shell"];
}

function BillingBody({ org, owner }: { org: string; owner: boolean }) {
  const q = useBilling(org);
  const plans = usePlans().data;
  const m = useBillingMutations(org);
  const goto = useGoto();
  const search = useSearch({ strict: false }) as { checkout?: string };
  const [interval, setInterval] = useState<Interval>("month");
  const [email, setEmail] = useState<string>();
  const [downgrade, setDowngrade] = useState(false);
  const b = q.data;
  const said = useRef(false);

  // The browser comes back from checkout to ?checkout=success; the plan is already changed by then.
  useEffect(() => {
    if (search.checkout === "success" && b && !said.current) {
      said.current = true;
      toast.success(`You're on ${b.plan_name}`, { description: "The new limits apply now." });
    }
  }, [search.checkout, b]);

  if (q.isLoadingError) return <LoadErrorCard query={q} what="billing" />;
  if (!b) return <Skeleton className="h-64" />;
  const help = owner ? undefined : "Only an owner can change billing.";
  const rank = (id: string) => plans?.find((p) => p.id === id)?.rank ?? 0;
  const choose = (plan: string) => {
    if (plan === "hobby") return setDowngrade(true);
    m.checkout.mutate({ plan, interval }, { onSuccess: (r) => goto(r.url), onError: (e) => toast.error(problem(e, "Couldn't start checkout.")) });
  };
  const pm = b.payment_method;
  return (
    <>
      <FormCard title="Current plan" description={b.price_cents === 0 ? "Free, with no card needed." : `${money(b.price_cents)} per month${b.interval === "year" ? ", paid yearly" : ""}.`} help={b.renews_at ? `Renews ${when(b.renews_at)}.` : "Nothing renews."}>
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-2xl font-semibold tracking-[var(--tracking-title)]">{b.plan_name}</span><Pill solid>Current plan</Pill>
          <span className="ml-auto flex gap-2">
            <Button variant="secondary" size="sm" asChild><NavLink href={paths.teamSettings(org, "invoices")}>Invoices</NavLink></Button>
            <Button variant="secondary" size="sm" asChild><NavLink href={paths.usage(org)}>Usage</NavLink></Button>
          </span>
        </div>
      </FormCard>

      <section aria-labelledby="change-plan">
        <div className="mb-3 flex items-center justify-between gap-3">
          <h2 id="change-plan" className="text-xl font-semibold tracking-[-0.4px]">Change plan</h2>
          <Segmented label="Billing interval" value={interval} onChange={setInterval} options={[{ value: "month", label: "Monthly" }, { value: "year", label: "Yearly · 2 months free" }]} />
        </div>
        <div className="grid gap-3 sm:grid-cols-3">
          {b.catalog.map((c) => {
            const p = plans?.find((x) => x.id === c.plan);
            const current = c.plan === b.plan && (c.plan === "hobby" || b.interval === interval);
            const price = interval === "year" ? c.annual_price_cents : c.price_cents;
            const up = rank(c.plan) > rank(b.plan);
            return (
              <div key={c.plan} role="group" aria-label={c.name} className={cn("flex flex-col rounded-md bg-surface p-4", c.plan === b.plan ? "shadow-[0_0_0_1px_var(--ds-blue-700)]" : "shadow-card")}>
                <div className="font-semibold">{c.name}</div>
                <div className="mt-1"><span className="text-2xl font-semibold tracking-[var(--tracking-title)]">{money(price)}</span><span className="text-muted"> / month</span></div>
                <ul className="mt-3 flex-1 space-y-1 text-muted">{p ? bullets(p.limits).map((t) => <li key={t}>{t}</li>) : null}</ul>
                <Button className="mt-4" variant={up ? "primary" : "secondary"} disabled={!owner || current || m.checkout.isPending} onClick={() => choose(c.plan)}>
                  {current ? "Current plan" : c.plan === "hobby" ? "Downgrade" : up ? `Upgrade to ${c.name}` : `Switch to ${c.name}`}
                </Button>
              </div>
            );
          })}
        </div>
        {help && <p className="mt-2 text-muted">{help}</p>}
      </section>

      <FormCard title="Payment method" description="Cards are handled by our payment provider. Transform never sees the number."
        help={pm ? `Expires ${String(pm.exp_month).padStart(2, "0")}/${pm.exp_year}.` : "A card is asked for when you upgrade."}
        action={pm ? { label: "Manage", disabled: !owner, pending: m.portal.isPending, onClick: () => m.portal.mutate(undefined, { onSuccess: (r) => goto(r.url), onError: (e) => toast.error(problem(e, "Couldn't open the portal.")) }) } : undefined}>
        {pm ? <div className="flex items-center gap-2"><CreditCard className="size-4 text-muted" strokeWidth={1.5} /><span>{pm.brand} ending in <span className="font-mono">{pm.last4}</span></span></div> : <span className="text-muted">No card on file.</span>}
      </FormCard>

      <FormCard title="Billing email" description="Receipts and billing notices go here." help={help ?? "An owner can change it."}
        action={{ label: "Save", disabled: !owner || email === undefined || email === b.billing_email, pending: m.email.isPending, onClick: () => m.email.mutate(email!, { onSuccess: () => { toast.success("Billing email saved"); setEmail(undefined); }, onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
        <Input aria-label="Billing email" type="email" value={email ?? b.billing_email} readOnly={!owner} onChange={(e) => setEmail(e.target.value)} wrapperClassName="max-w-sm" />
      </FormCard>

      <ConfirmDialog open={downgrade} onOpenChange={setDowngrade} tone="danger" title="Go back to Hobby?" confirmLabel="Downgrade"
        description="Hobby limits apply at once. Anything over them stops being allowed, such as extra services or domains, but nothing is deleted. Nothing is refunded."
        onConfirm={() => m.cancel.mutateAsync().then(() => void toast.success("You're on Hobby"))} />
    </>
  );
}

export function BillingPage() {
  return <TeamPage title="Billing" description="Your plan, payment method and billing email.">{(c) => <BillingBody org={c.org} owner={c.owner} />}</TeamPage>;
}
