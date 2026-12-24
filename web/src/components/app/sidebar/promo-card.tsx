import { useParams, useRouter } from "@tanstack/react-router";
import { X } from "lucide-react";
import { useState } from "react";
import { useOrgPlan } from "@/api/org";
import { Button } from "@/components/ui/button";
import { paths } from "@/lib/paths";

export const PROMO_KEY = "promo-dismissed";
const DAYS = 30;
const hidden = () => {
  const at = Number(localStorage.getItem(PROMO_KEY));
  return Number.isFinite(at) && at > 0 && Date.now() - at < DAYS * 86_400_000;
};

/** On Hobby only: what Pro adds, and the way to it. Closing it hides it in this browser for 30 days. */
export function PromoCard() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const router = useRouter();
  const hobby = useOrgPlan(org).data?.plan.id === "hobby";
  const [gone, setGone] = useState(hidden);
  if (!org || !hobby || gone) return null;
  return (
    <aside aria-label="Upgrade" className="relative mx-3 mb-3 rounded-lg border border-[var(--ds-alpha-400)] p-4">
      <button aria-label="Dismiss" onClick={() => { localStorage.setItem(PROMO_KEY, String(Date.now())); setGone(true); }} className="absolute right-2 top-2 flex size-6 items-center justify-center rounded-full text-muted hover:bg-hover hover:text-fg">
        <X className="size-4" strokeWidth={1.5} />
      </button>
      <div className="pr-6 text-base font-medium leading-5">Keep services awake</div>
      <p className="mt-1 text-muted">Always-on, observability and more with Pro.</p>
      <Button variant="primary" className="mt-3 h-10 w-full" onClick={() => router.history.push(paths.billing(org))}>Upgrade</Button>
    </aside>
  );
}
