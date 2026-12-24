import { Link } from "@tanstack/react-router";
import { ArrowRight, ChevronRight } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useState, type CSSProperties } from "react";
import { cn } from "@/lib/cn";
import { BlurText, GridBackdrop, enter } from "./effects";
import { Container, useSignedIn } from "./layout";
import { mkBtnPrimary, mkBtnSecondary } from "./plan-cards";
import { useCanAnimate, useInView, usePhaseLoop, useReducedMotion } from "./motion";

/**
 * The headline number. Benchmarked, not yet measured in production: control-plane/tests/integration/deploy/
 * wake_bench_realagent_test.go timed 200 wakes on one development host at p50 20.8 ms, p95 27.1 ms, max 35.4 ms, so 38 ms
 * is a conservative figure. Replace it with the production median before launch (Business_strategy.md §9).
 */
export const WAKE_MS = 38;

/* -- the wake core ------------------------------------------------------------------------------------------------------ */
type Phase = "sleep" | "request" | "wake" | "ready";
const PHASES = [["sleep", 2600], ["request", 820], ["wake", 420], ["ready", 3600]] as const satisfies readonly (readonly [Phase, number])[];
const STATUS: Record<Phase, { label: string; dot: string }> = {
  sleep: { label: "Asleep", dot: "bg-[var(--ds-gray-600)]" },
  request: { label: "Request received", dot: "bg-amber" },
  wake: { label: "Waking", dot: "bg-amber" },
  ready: { label: `Woke in ${WAKE_MS} ms`, dot: "bg-teal" },
};
/** Wires into the core's left edge (x=172) and out of its right edge (x=348). viewBox 520. */
const WIRES_IN = ["M0 260 H172", "M24 96 C118 96 120 236 172 246", "M24 424 C118 424 120 284 172 274"];
const WIRE_OUT = "M348 260 H520";

/**
 * The hero's one animation (Business_strategy.md §11): a sleeping server, dim, with a faint bloom. A request runs down a
 * wire, the server wakes (the bloom flares, a ripple goes out, a lit edge circles the box) and the status says how long it
 * took; the response leaves on the right, then it falls asleep again. 7.4s loop, only while on screen. Reduced motion
 * and jsdom see the awake frame.
 */
export function WakeCore() {
  const canAnimate = useCanAnimate();
  const [ref, inView] = useInView<HTMLDivElement>({ once: false, margin: "0px" });
  const run = canAnimate && inView;
  const phase = usePhaseLoop(PHASES, run, "ready");
  const s = STATUS[phase];
  return (
    <div
      ref={ref}
      className="wc relative mx-auto aspect-square w-full max-w-[480px]"
      data-phase={phase}
      data-run={run}
      role="img"
      aria-label={`A request reaches a sleeping server and wakes it in ${WAKE_MS} milliseconds`}
    >
      <div className="wc-bloom" aria-hidden />
      <svg viewBox="0 0 520 520" className="absolute inset-0 size-full overflow-visible" aria-hidden>
        <defs>
          <filter id="wc-soft" x="-50%" y="-50%" width="200%" height="200%"><feGaussianBlur stdDeviation="3" /></filter>
        </defs>
        <g className="wc-rings fill-none" stroke="var(--ds-alpha-400)">
          <circle cx="260" cy="260" r="132" />
          <g className="wc-orbit">
            <circle cx="260" cy="260" r="190" strokeDasharray="2 7" />
            <circle cx="450" cy="260" r="3" fill="var(--ds-gray-900)" stroke="none" />
          </g>
          <g className="wc-orbit rev">
            <circle cx="260" cy="260" r="248" strokeDasharray="1 11" />
            <circle cx="260" cy="12" r="2.5" fill="var(--ds-gray-600)" stroke="none" />
          </g>
        </g>
        <g fill="none" strokeLinecap="round">
          {[...WIRES_IN, WIRE_OUT].map((d) => <path key={d} d={d} stroke="var(--ds-alpha-400)" strokeDasharray="3 5" />)}
          {WIRES_IN.map((d, i) => (
            <g key={d} style={{ ["--d" as string]: `${i * 110}ms` }}>
              <path d={d} pathLength={1} className="wc-comet in" stroke="var(--ds-teal-700)" strokeWidth="6" filter="url(#wc-soft)" />
              <path d={d} pathLength={1} className="wc-comet in" stroke="var(--mk-comet)" strokeWidth="1.75" />
            </g>
          ))}
          <path d={WIRE_OUT} pathLength={1} className="wc-comet out" stroke="var(--ds-teal-700)" strokeWidth="6" filter="url(#wc-soft)" />
          <path d={WIRE_OUT} pathLength={1} className="wc-comet out" stroke="var(--mk-comet)" strokeWidth="1.75" />
        </g>
        {[0, 180].map((d) => <circle key={d} className="wc-ripple fill-none" cx="260" cy="260" r="96" stroke="var(--ds-teal-700)" strokeWidth="1.5" style={{ ["--d" as string]: `${d}ms` }} />)}
      </svg>

      <div aria-hidden className="wc-core mk-beam absolute left-1/2 top-1/2 flex size-[34%] -translate-x-1/2 -translate-y-1/2 flex-col justify-between rounded-[24%] p-[7%]">
        <div className="flex items-center justify-between font-mono text-[11px] text-faint">
          <span>api</span>
          <span className="wc-led size-2 rounded-full" />
        </div>
        <div className="space-y-[9%]">
          {[0.92, 0.58, 0.76].map((w) => <div key={w} className="wc-bar h-[7px] rounded-full" style={{ "--w": w } as CSSProperties}><i /></div>)}
        </div>
        <div className="flex gap-1">{Array.from({ length: 6 }, (_, i) => <span key={i} className="size-1 rounded-full bg-[var(--ds-alpha-400)]" />)}</div>
      </div>

      <div aria-hidden className="pointer-events-none absolute left-[60%] top-[28%] font-mono text-faint">
        {[0, 600, 1200].map((d, i) => <span key={d} className="wc-z absolute" style={{ ["--d" as string]: `${d}ms`, left: i * 9, fontSize: 12 + i * 4 } as CSSProperties}>z</span>)}
      </div>

      <span aria-hidden className="wc-tag req absolute left-[2%] top-[calc(50%-34px)] rounded-full bg-surface px-2.5 py-1 font-mono text-[11px] shadow-[0_0_0_1px_var(--ds-alpha-400)]">GET /</span>
      <span aria-hidden className="wc-tag res absolute right-[2%] top-[calc(50%-34px)] rounded-full bg-surface px-2.5 py-1 font-mono text-[11px] text-teal shadow-[0_0_0_1px_var(--ds-alpha-400)]">200 OK</span>

      <div aria-hidden className="absolute left-1/2 top-[75%] -translate-x-1/2">
        <div className="inline-flex h-8 items-center gap-2 overflow-hidden rounded-full bg-surface/80 px-3 font-mono text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)] backdrop-blur">
          <span className={cn("size-1.5 rounded-full transition-colors duration-300", s.dot)} />
          <AnimatePresence mode="popLayout" initial={false}>
            <motion.span
              key={s.label}
              className="whitespace-nowrap"
              initial={{ opacity: 0, y: 8, filter: "blur(4px)" }}
              animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
              exit={{ opacity: 0, y: -8, filter: "blur(4px)" }}
              transition={{ duration: 0.28, ease: [0.22, 1, 0.36, 1] }}
            >
              {s.label}
            </motion.span>
          </AnimatePresence>
        </div>
      </div>
    </div>
  );
}

/* -- rotator ------------------------------------------------------------------------------------------------------------ */
const LINES = ["For portfolio projects", "For side-project APIs", "For small teams"];

/** Three audience lines; the active one is bright, the rest dim. Advances every 2.4s, pauses on hover and focus. */
export function Rotator() {
  const reduced = useReducedMotion();
  const [i, setI] = useState(0);
  const [paused, setPaused] = useState(false);
  useEffect(() => {
    if (reduced || paused) return;
    const t = setInterval(() => setI((x) => (x + 1) % LINES.length), 2400);
    return () => clearInterval(t);
  }, [reduced, paused]);
  return (
    <ul className="space-y-2" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}>
      {LINES.map((l, k) => (
        <li key={l} className={cn("flex items-center gap-3 text-lg tracking-[-0.4px] transition-opacity duration-500", reduced || k === i ? "opacity-100" : "opacity-40")}>
          <span aria-hidden className={cn("h-px bg-fg transition-[width] duration-500 ease-[var(--mk-ease)]", !reduced && k === i ? "w-5" : "w-2")} />
          {l}
        </li>
      ))}
    </ul>
  );
}

/* -- framework wall ----------------------------------------------------------------------------------------------------- */
const FRAMEWORKS = ["Next.js", "Vite", "Astro", "Remix", "SvelteKit", "Express", "FastAPI", "Django", "Rails", "Go", "Docker"];

/** Plain wordmarks, not logos: we show names, we do not borrow brands. Two copies scroll left; the edges fade. */
export function Marquee() {
  const row = (hidden?: boolean) => (
    <ul className="flex shrink-0 items-center gap-14 pr-14" aria-hidden={hidden || undefined}>
      {FRAMEWORKS.map((f) => <li key={f} className="whitespace-nowrap text-xl font-semibold tracking-[-0.8px] text-faint transition-colors duration-200 hover:text-fg">{f}</li>)}
    </ul>
  );
  return (
    <section aria-label="Works with" className="py-8">
      <p className="mb-6 text-center font-mono text-xs uppercase tracking-[0.08em] text-faint">Deploys what you already build</p>
      <div className="mk-marquee overflow-hidden">
        <div className="mk-marquee-track flex w-max">{row()}{row(true)}</div>
      </div>
    </section>
  );
}

/* -- hero --------------------------------------------------------------------------------------------------------------- */
export function Hero() {
  const signedIn = useSignedIn();
  return (
    <section className="relative isolate overflow-hidden">
      <GridBackdrop className="-z-10" />
      <Container className="flex min-h-[calc(100svh-64px)] flex-col pt-8 md:pt-12">
        <div className="mk-enter flex justify-center" style={enter(0)}>
          <Link to="/docs/storage" className="group inline-flex h-8 items-center gap-2 whitespace-nowrap rounded-full bg-bg/70 pl-1.5 pr-3 text-sm font-medium shadow-[0_0_0_1px_var(--ds-alpha-400)] backdrop-blur transition-colors duration-150 hover:bg-hover">
            <span className="rounded-full bg-blue px-2 py-0.5 text-xs text-white">New</span>
            S3-compatible storage is here
            <span className="inline-flex items-center text-muted"><span className="max-sm:sr-only">Read more</span> <ChevronRight className="size-4 transition-transform duration-150 group-hover:translate-x-0.5" strokeWidth={1.5} /></span>
          </Link>
        </div>

        <div className="grid flex-1 items-center gap-10 py-12 lg:grid-cols-[minmax(0,1fr)_420px] lg:gap-x-8 xl:grid-cols-[minmax(0,1.25fr)_480px_minmax(0,0.75fr)]">
          <div>
            <h1 className="text-[44px] font-normal leading-[46px] tracking-[-2.2px] md:text-[64px] md:leading-[64px] md:tracking-[-3.84px]">
              <BlurText lines={["Ship it free.", "It wakes in milliseconds."]} delay={120} />
            </h1>
            <p className="mk-enter mt-6 max-w-[460px] text-lg leading-7 tracking-[-0.2px] text-muted md:text-xl md:leading-8" style={enter(450)}>
              Deploy apps, APIs and portfolio projects. Your services sleep when idle and answer the next request before anyone notices.
            </p>
            <div className="mk-enter mt-8 flex flex-wrap gap-3" style={enter(600)}>
              <Link to={signedIn ? "/" : "/signup"} className={cn(mkBtnPrimary, "group")}>
                {signedIn ? "Go to dashboard" : "Deploy now"}
                <ArrowRight className="size-4 transition-transform duration-150 group-hover:translate-x-0.5" strokeWidth={1.75} />
              </Link>
              <Link to="/pricing" className={mkBtnSecondary}>See pricing</Link>
            </div>
            <p className="mk-enter mt-4 text-[13px] text-faint" style={enter(700)}>No credit card. Custom domain included.</p>
          </div>
          <div className="mk-enter" style={enter(250)}><WakeCore /></div>
          <div className="mk-enter lg:col-start-1 xl:col-start-auto xl:justify-self-end" style={enter(800)}><Rotator /></div>
        </div>

        <div className="mk-enter border-t border-line" style={enter(900)}><Marquee /></div>
      </Container>
    </section>
  );
}
