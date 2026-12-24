import { Check, Minus, Plus } from "lucide-react";
import { Accordion } from "radix-ui";
import { useState } from "react";
import { Segmented } from "@/components/ui/segmented";
import { Container, mkH1, mkH2, mkLead, useSignedIn } from "./layout";
import { Reveal, usePageMeta } from "./motion";
import { PlanCards } from "./plan-cards";
import { COMPARE, FAQ, PLANS, type Cell } from "./plans";

function CellView({ v }: { v: Cell }) {
  if (v === true) return <><Check className="size-4 text-teal" strokeWidth={1.75} aria-hidden /><span className="sr-only">Included</span></>;
  if (v === false) return <><Minus className="size-4 text-faint" strokeWidth={1.5} aria-hidden /><span className="sr-only">Not included</span></>;
  return <>{v}</>;
}

export function PricingPage() {
  usePageMeta("Pricing", "Hobby is free. Pro is one price per team. Compare every limit.");
  const signedIn = useSignedIn();
  const [yearly, setYearly] = useState(false);
  return (
    <>
      <section className="pb-16 pt-16 text-center md:pt-24">
        <Container>
          <h1 className={mkH1}>Start free. Pay when it matters.</h1>
          <p className={`${mkLead} mx-auto mt-6 max-w-2xl`}>Hobby has no trial and no card. Pro is one price per team, not per seat.</p>
          <div className="mt-8 flex justify-center">
            <Segmented label="Billing interval" value={yearly ? "year" : "month"} onChange={(v) => setYearly(v === "year")} options={[{ value: "month", label: "Monthly" }, { value: "year", label: "Yearly (2 months free)" }]} />
          </div>
        </Container>
      </section>
      <section aria-label="Plans" className="pb-24">
        <Container>
          <PlanCards yearly={yearly} signedIn={signedIn} />
          <p className="mt-4 text-center text-[13px] text-faint">Prices are a draft and may change before launch.</p>
        </Container>
      </section>
      <section id="compare" className="border-t border-line py-24">
        <Container>
          <Reveal><h2 className={`${mkH2} max-w-3xl`}>Compare plans</h2></Reveal>
          <div className="relative mt-12 overflow-x-auto md:overflow-visible">
            <table className="w-full min-w-[640px] text-left text-sm">
              <caption className="sr-only">Every plan limit, by plan</caption>
              <thead>
                <tr>
                  <th scope="col" className="border-b md:sticky md:top-16 md:z-10 border-line bg-bg p-3 font-medium text-muted">Feature</th>
                  {PLANS.map((p) => <th key={p.id} scope="col" className="border-b md:sticky md:top-16 md:z-10 border-line bg-bg p-3 font-medium">{p.name}</th>)}
                </tr>
              </thead>
              {COMPARE.map((g) => (
                <tbody key={g.group}>
                  <tr><th colSpan={4} scope="colgroup" className="pb-2 pt-8 text-left text-xs font-medium uppercase tracking-[0.04em] text-faint">{g.group}</th></tr>
                  {g.rows.map((r) => (
                    <tr key={r.label} className="border-b border-line">
                      <th scope="row" className="p-3 font-normal text-muted">{r.label}</th>
                      {([r.hobby, r.team, r.scale] as Cell[]).map((v, i) => <td key={i} className="p-3"><span className="inline-flex items-center gap-2"><CellView v={v} /></span></td>)}
                    </tr>
                  ))}
                </tbody>
              ))}
            </table>
          </div>
        </Container>
      </section>
      <section className="border-t border-line py-24" id="faq">
        <Container className="max-w-3xl">
          <Reveal><h2 className={mkH2}>Questions</h2></Reveal>
          <Accordion.Root type="single" collapsible className="mt-12 divide-y divide-line border-y border-line">
            {FAQ.map((f) => (
              <Accordion.Item key={f.q} value={f.q}>
                <Accordion.Header asChild><h3>
                  <Accordion.Trigger className="group flex min-h-14 w-full items-center justify-between gap-4 py-3 text-left text-base font-medium">
                    {f.q}
                    <Plus className="size-4 shrink-0 text-muted transition-transform duration-200 group-data-[state=open]:rotate-45" strokeWidth={1.5} aria-hidden />
                  </Accordion.Trigger>
                </h3></Accordion.Header>
                <Accordion.Content className="overflow-hidden text-muted data-[state=closed]:animate-[td-fade-out_150ms_ease-out] data-[state=open]:animate-[td-fade-in_200ms_ease-out]"><p className="pb-4 leading-6">{f.a}</p></Accordion.Content>
              </Accordion.Item>
            ))}
          </Accordion.Root>
        </Container>
      </section>
    </>
  );
}
