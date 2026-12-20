import { Link } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { cn } from "@/lib/cn";
import { stagger, Reveal, useCountTo } from "./motion";
import { PLANS, type PlanCard } from "./plans";

export const mkBtn = "inline-flex h-10 items-center justify-center gap-2 rounded-full px-[18px] text-base font-medium tracking-[var(--tracking-ui)] transition-colors duration-150";
export const mkBtnPrimary = `${mkBtn} bg-fg text-bg hover:bg-fg/85`;
export const mkBtnSecondary = `${mkBtn} bg-bg text-fg shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover`;

/** A price that counts to its new value (400ms) when the billing interval changes. */
export function Price({ value }: { value: number }) {
  const shown = useCountTo(value, 400);
  const whole = Number.isInteger(value);
  return <span className="num">{whole ? Math.round(shown) : shown.toFixed(2)}</span>;
}

function Card({ plan, yearly, signedIn }: { plan: PlanCard; yearly: boolean; signedIn?: boolean }) {
  const price = yearly ? plan.yearly : plan.monthly;
  return (
    <div className={cn("relative flex h-full flex-col rounded-xl bg-surface p-6", plan.popular ? "shadow-[0_0_0_1px_var(--ds-gray-1000)]" : "shadow-card")} data-plan={plan.id}>
      {plan.popular && <span className="absolute right-4 top-4 rounded-full bg-fg px-2 py-0.5 text-xs font-medium text-bg">Most popular</span>}
      <h3 className="text-xl font-semibold tracking-[-0.6px]">{plan.name}</h3>
      <p className="mt-1 text-muted">{plan.tagline}</p>
      <div className="mt-6 flex items-baseline gap-1" aria-label={price === 0 ? "Free" : `$${price} per month`}>
        <span className="text-5xl font-medium tracking-[-2.4px]">$<Price value={price} /></span>
        <span className="text-muted">/ month{plan.monthly > 0 && " per team"}</span>
      </div>
      <div className="mt-1 h-5 text-[13px] text-faint">{plan.monthly === 0 ? "No credit card" : yearly ? "Billed yearly, two months free" : "Billed monthly"}</div>
      <Link to={signedIn ? "/" : "/signup"} className={cn(plan.popular ? mkBtnPrimary : mkBtnSecondary, "mt-5 w-full")}>{signedIn ? "Go to dashboard" : plan.cta}</Link>
      <ul className="mt-6 space-y-3 text-sm">
        {plan.highlights.map((h) => (
          <li key={h} className="flex gap-2.5"><Check className="mt-0.5 size-4 shrink-0 text-teal" strokeWidth={1.75} /><span>{h}</span></li>
        ))}
      </ul>
    </div>
  );
}

export function PlanCards({ yearly = false, signedIn }: { yearly?: boolean; signedIn?: boolean }) {
  return (
    <div className="grid gap-4 md:grid-cols-3">
      {PLANS.map((p, i) => (
        <Reveal key={p.id} delay={stagger(i)}><Card plan={p} yearly={yearly} signedIn={signedIn} /></Reveal>
      ))}
    </div>
  );
}
