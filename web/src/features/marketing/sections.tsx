import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, X } from "lucide-react";
import { useEffect, useState } from "react";
import { CopyButton } from "@/components/ui/copy-button";
import { cn } from "@/lib/cn";
import { WAKE_MS } from "./hero";
import { Container, mkH2, mkLead, mkSection, PRODUCTS, useSignedIn } from "./layout";
import { PlanCards, mkBtnPrimary } from "./plan-cards";
import { Reveal, spotlight, stagger, useCanAnimate, useInView } from "./motion";

/* -- framework marquee ------------------------------------------------------------------------------------------------------- */
const FRAMEWORKS = ["Next.js", "Vite", "Astro", "Remix", "SvelteKit", "Express", "FastAPI", "Django", "Rails", "Go", "Docker"];

/** Plain wordmarks, not logos: we show names, we do not borrow brands. Two copies scroll left; the edges fade. */
export function Marquee() {
  const row = (hidden?: boolean) => (
    <ul className="flex shrink-0 items-center gap-16 pr-16" aria-hidden={hidden || undefined}>
      {FRAMEWORKS.map((f) => <li key={f} className="whitespace-nowrap font-mono text-base text-faint">{f}</li>)}
    </ul>
  );
  return (
    <section aria-label="Works with" className="border-y border-line py-8">
      <Container>
        <p className="mb-6 text-center text-[13px] text-faint">Deploys what you already build</p>
        <div className="mk-marquee overflow-hidden">
          <div className="mk-marquee-track flex w-max">{row()}{row(true)}</div>
        </div>
      </Container>
    </section>
  );
}

/* -- proof 1: sleep and wake -------------------------------------------------------------------------------------------------- */
const TL_BEFORE = [40, 70, 100, 130, 160];
const TL_AFTER = [430, 460, 490, 520];

export function WakeTimeline() {
  const [ref, inView] = useInView<HTMLDivElement>();
  return (
    <div ref={ref} data-in={inView} className="tl mk-card p-6">
      <div className="mb-4 flex items-center justify-between font-mono text-xs uppercase tracking-[0.04em] text-faint"><span>Response time</span><span>Last 60 min</span></div>
      <svg viewBox="0 0 560 300" className="h-auto w-full" role="img" aria-label={`Requests arrive, the service sleeps while idle, and the next request wakes it in ${WAKE_MS} milliseconds`}>
        <rect x="190" y="40" width="208" height="200" rx="8" className="fill-hover" />
        <text x="294" y="150" textAnchor="middle" className="fill-faint font-mono" fontSize="12">asleep, no requests</text>
        <line x1="20" y1="212" x2="540" y2="212" className="stroke-line" />
        <path d="M20 212 L180 212 L398 212 L400 80 L414 212 L540 212" pathLength="1" className="mk-line fill-none stroke-teal" strokeWidth="2" strokeLinejoin="round" />
        <text x="408" y="70" textAnchor="middle" className="fill-fg font-mono" fontSize="13">{WAKE_MS} ms</text>
        {[...TL_BEFORE, 400, ...TL_AFTER].map((x, i) => (
          <circle key={x} cx={x} cy="240" r="4" className={cn("mk-dot", x === 400 ? "fill-teal" : "fill-muted")} style={{ ["--d" as string]: `${i * 40}ms` }} />
        ))}
        <g className="fill-faint font-mono" fontSize="11"><text x="20" y="278">0</text><text x="280" y="278" textAnchor="middle">30 min</text><text x="540" y="278" textAnchor="end">60 min</text></g>
      </svg>
    </div>
  );
}

function FeatureLinks({ items }: { items: { label: string; to: string }[] }) {
  return (
    <ul className="mt-8 divide-y divide-line border-y border-line">
      {items.map((i) => (
        <li key={i.label}>
          <Link to={i.to} className="group flex h-12 items-center justify-between text-base transition-colors duration-150 hover:text-muted">
            {i.label}<ArrowRight className="size-4 text-faint transition-transform duration-150 group-hover:translate-x-1" strokeWidth={1.5} />
          </Link>
        </li>
      ))}
    </ul>
  );
}

export function ProofSleep() {
  return (
    <section className={mkSection} id="sleep">
      <Container className="grid items-center gap-12 lg:grid-cols-2 lg:gap-20">
        <Reveal>
          <h2 className={mkH2}>Sleeps for free. Wakes in milliseconds.</h2>
          <p className={cn(mkLead, "mt-6")}>Idle services sleep, so a free plan can afford them. The next request wakes the service while the edge holds it.</p>
          <div className="mt-8 flex items-baseline gap-3"><span className="font-mono text-5xl tracking-[-2px]">{WAKE_MS} ms</span><span className="text-muted">median wake</span></div>
          <FeatureLinks items={[{ label: "How sleep and wake works", to: "/docs/sleep-and-wake" }, { label: "Watch wake times in Observability", to: "/docs/observability" }, { label: "Keep a service always on", to: "/docs/sleep-and-wake" }]} />
        </Reveal>
        <Reveal delay={stagger(2)}><WakeTimeline /></Reveal>
      </Container>
    </section>
  );
}

/* -- proof 2: only what changed deploys --------------------------------------------------------------------------------------- */
const SCRIPT = ["› Found 3 services in transform.yaml", "› api: building (services/api/server.ts matched services/api/**)", "› web: skipped, no watched changes", "› docs: skipped, no watched changes", "✓ api ready in 41s"];
const CMD = "git push origin main";

/** Types the command at 35ms a character, then prints a line every 120ms. Plays once when it scrolls into view; finished at once otherwise. */
export function TypingTerminal() {
  const animate = useCanAnimate();
  const [ref, inView] = useInView<HTMLDivElement>();
  const [typed, setTyped] = useState(animate ? 0 : CMD.length);
  const [lines, setLines] = useState(animate ? 0 : SCRIPT.length);
  const done = typed >= CMD.length && lines >= SCRIPT.length;
  useEffect(() => {
    if (!animate || !inView) return;
    let n = 0;
    let t: ReturnType<typeof setTimeout>;
    const typeNext = () => {
      n += 1;
      setTyped(n);
      if (n < CMD.length) t = setTimeout(typeNext, 35);
      else {
        let k = 0;
        const next = () => {
          k += 1;
          setLines(k);
          if (k < SCRIPT.length) t = setTimeout(next, 120);
        };
        t = setTimeout(next, 250);
      }
    };
    t = setTimeout(typeNext, 300);
    return () => clearTimeout(t);
  }, [animate, inView]);
  return (
    <div ref={ref} className="mk-card overflow-hidden" role="group" aria-label="A push to GitHub deploys only the api service">
      <div className="flex h-10 items-center gap-1.5 border-b border-line px-4"><span className="size-2.5 rounded-full bg-active" /><span className="size-2.5 rounded-full bg-active" /><span className="size-2.5 rounded-full bg-active" /></div>
      <div className="min-h-[220px] space-y-1 p-4 font-mono text-[13px] leading-5">
        <div><span className="text-faint">$ </span>{CMD.slice(0, typed)}{!done && <span className="mk-caret ml-px inline-block h-4 w-[7px] translate-y-0.5 bg-fg" />}</div>
        {SCRIPT.slice(0, lines).map((l, i) => <div key={l} className={cn(l.startsWith("✓") ? "text-teal" : l.includes("skipped") ? "text-faint" : "text-muted", i === lines - 1 && animate && "animate-[td-fade-in_150ms_ease-out]")}>{l}</div>)}
        {done && <div className="pt-2"><span className="inline-flex h-7 items-center rounded-full bg-hover px-3 text-xs text-fg animate-[td-pop-in_200ms_var(--td-ease-out)]">api.your-name.transform.app</span></div>}
      </div>
    </div>
  );
}

export function ProofMonorepo() {
  return (
    <section className={cn(mkSection, "border-t border-line")} id="changed">
      <Container className="grid items-center gap-12 lg:grid-cols-2 lg:gap-20">
        <Reveal delay={stagger(1)} className="order-2 lg:order-1"><TypingTerminal /></Reveal>
        <Reveal className="order-1 lg:order-2">
          <h2 className={mkH2}>Push a monorepo. Only what changed deploys.</h2>
          <p className={cn(mkLead, "mt-6")}>Each service watches its own folders. Edit one, and only that one builds. The rest say why they were skipped.</p>
          <FeatureLinks items={[{ label: "Describe services in transform.yaml", to: "/docs/transform-yaml" }, { label: "Watched folders and skipped deploys", to: "/docs/deployments" }, { label: "Deploy from the command line", to: "/docs/cli" }]} />
        </Reveal>
      </Container>
    </section>
  );
}

/* -- proof 3: pro features on the free plan ----------------------------------------------------------------------------------- */
const ROWS: { label: string; ours: string; theirs: string }[] = [
  { label: "Custom domains", ours: "3 included", theirs: "Often paid" },
  { label: "Wake from sleep", ours: "Milliseconds", theirs: "Seconds, or no sleep" },
  { label: "Firewall rules", ours: "3 included", theirs: "Often a paid add-on" },
  { label: "S3-compatible keys", ours: "Included", theirs: "Rarely offered" },
  { label: "Sandboxes", ours: "1 included", theirs: "Rarely offered" },
];

function Tick({ d }: { d: number }) {
  return (
    <svg viewBox="0 0 16 16" className="size-4 shrink-0 text-teal" fill="none" aria-hidden>
      <path d="M3 8.5l3.2 3.2L13 4.5" pathLength="1" className="mk-tick" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" style={{ ["--d" as string]: `${d}ms` }} />
    </svg>
  );
}

export function ProofFree() {
  const [ref, inView] = useInView<HTMLDivElement>();
  return (
    <section className={cn(mkSection, "border-t border-line")} id="free">
      <Container>
        <Reveal className="max-w-3xl">
          <h2 className={mkH2}>Pro features on the free plan.</h2>
          <p className={cn(mkLead, "mt-6")}>The things most hosts hold back until you pay are in Hobby from day one.</p>
        </Reveal>
        <Reveal delay={stagger(2)}>
          <div ref={ref} data-in={inView} className="mt-12 overflow-hidden rounded-xl bg-surface shadow-card">
            <table className="w-full text-left text-base">
              <caption className="sr-only">Transform Hobby compared with a typical free tier</caption>
              <thead>
                <tr className="border-b border-line text-sm text-muted"><th scope="col" className="p-4 font-medium sm:p-5">Feature</th><th scope="col" className="p-4 font-medium text-fg sm:p-5">Transform Hobby</th><th scope="col" className="p-4 font-medium sm:p-5">Typical free tier</th></tr>
              </thead>
              <tbody>
                {ROWS.map((r, i) => (
                  <tr key={r.label} className="border-b border-line last:border-0">
                    <th scope="row" className="p-4 font-normal sm:p-5">{r.label}</th>
                    <td className="p-4 sm:p-5"><span className="inline-flex items-center gap-2"><Tick d={i * 80} />{r.ours}</span></td>
                    <td className="p-4 text-muted sm:p-5"><span className="inline-flex items-center gap-2"><X className="size-4 shrink-0 text-faint" strokeWidth={1.5} aria-hidden />{r.theirs}</span></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="mt-4 text-[13px] text-faint">"Typical" describes what free plans commonly leave out. It does not name any one company.</p>
        </Reveal>
      </Container>
    </section>
  );
}

/* -- everything you need ------------------------------------------------------------------------------------------------------ */
export function Everything() {
  const items = [PRODUCTS[2]!, PRODUCTS[3]!, PRODUCTS[4]!, PRODUCTS[5]!].concat([
    { id: "cdn", title: "CDN", blurb: "Cache rules, redirects and routing at the edge.", doc: "/docs/cdn", icon: PRODUCTS[0]!.icon },
    { id: "logs", title: "Logs and shell", blurb: "Search logs and open a shell in a running service.", doc: "/docs/logs-and-shell", icon: PRODUCTS[1]!.icon },
  ]);
  return (
    <section className={cn(mkSection, "border-t border-line")} id="everything">
      <Container>
        <Reveal><h2 className={cn(mkH2, "max-w-3xl")}>Everything you need to run it.</h2></Reveal>
        <div className="mt-12 grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {items.map((p, i) => (
            <Reveal key={p.id} delay={stagger(i)}>
              <Link to={p.doc} onPointerMove={spotlight} className="mk-card block h-full p-6">
                <p.icon className="size-6" strokeWidth={1.5} />
                <h3 className="mt-6 text-xl font-semibold tracking-[-0.6px]">{p.title}</h3>
                <p className="mt-2 text-muted">{p.blurb}</p>
              </Link>
            </Reveal>
          ))}
        </div>
      </Container>
    </section>
  );
}

/* -- pricing teaser and closing call to action --------------------------------------------------------------------------------- */
export function PricingTeaser() {
  const signedIn = useSignedIn();
  return (
    <section className={cn(mkSection, "border-t border-line")} id="plans">
      <Container>
        <Reveal className="flex flex-wrap items-end justify-between gap-4">
          <h2 className={cn(mkH2, "max-w-3xl")}>Start free. Upgrade when you need to.</h2>
          <Link to="/pricing" className="inline-flex items-center gap-1 text-base text-muted transition-colors duration-150 hover:text-fg">Compare plans <ArrowRight className="size-4" strokeWidth={1.5} /></Link>
        </Reveal>
        <div className="mt-12"><PlanCards signedIn={signedIn} /></div>
        <p className="mt-4 text-[13px] text-faint">Prices are a draft and may change before launch.</p>
      </Container>
    </section>
  );
}

export function ClosingCta() {
  const signedIn = useSignedIn();
  return (
    <section className={cn(mkSection, "border-t border-line text-center")}>
      <Container>
        <Reveal>
          <h2 className={cn(mkH2, "mx-auto max-w-3xl")}>Deploy your next idea for free.</h2>
          <div className="mt-10 flex flex-wrap items-center justify-center gap-3">
            <Link to={signedIn ? "/" : "/signup"} className={mkBtnPrimary}>{signedIn ? "Go to dashboard" : "Deploy now"}</Link>
            <span className="inline-flex h-10 items-center gap-1 rounded-full bg-bg pl-4 pr-1 font-mono text-sm shadow-[0_0_0_1px_var(--ds-alpha-400)]">
              transform deploy
              <CopyButton value="transform deploy" label="Copy command" />
            </span>
          </div>
          <p className="mt-4 text-[13px] text-faint"><Check className="mr-1 inline size-3.5" strokeWidth={1.5} />No credit card. <Link to="/pricing" className="underline-offset-2 hover:underline">See pricing</Link></p>
        </Reveal>
      </Container>
    </section>
  );
}

