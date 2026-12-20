import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { useEffect, useState } from "react";
import { cn } from "@/lib/cn";
import { Container, mkH1, mkLead, useSignedIn } from "./layout";
import { mkBtnPrimary, mkBtnSecondary } from "./plan-cards";
import { useInView, useReducedMotion } from "./motion";

/** The headline number. Seeded: it is NOT a measurement. Replace it with the live median before launch (Business_strategy.md §9). */
export const WAKE_MS = 38;

/** A request reaches a sleeping server, the server wakes, and a chip says how long that took. 6s loop; pauses off screen. */
export function WakeVisual() {
  const [ref, inView] = useInView<HTMLDivElement>({ once: false, margin: "0px" });
  return (
    <div ref={ref} className="wv w-full" data-run={inView}>
      <svg viewBox="0 0 536 357" className="h-auto w-full" role="img" aria-label={`A request reaches a sleeping server and wakes it in ${WAKE_MS} milliseconds`}>
        <defs>
          <radialGradient id="wv-g" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stopColor="var(--ds-blue-700)" stopOpacity="0.5" />
            <stop offset="55%" stopColor="var(--ds-teal-700)" stopOpacity="0.2" />
            <stop offset="100%" stopColor="var(--ds-teal-700)" stopOpacity="0" />
          </radialGradient>
        </defs>
        <circle className="wv-glow" cx="268" cy="178" r="178" fill="url(#wv-g)" />
        <circle cx="268" cy="178" r="110" className="fill-none stroke-line" strokeDasharray="2 6" />
        <line x1="0" y1="178" x2="208" y2="178" className="stroke-line" strokeDasharray="4 6" />
        <g>
          <rect x="208" y="118" width="120" height="120" rx="24" className="fill-surface stroke-line" strokeWidth="1" />
          {[142, 164, 186].map((y) => <rect key={y} x="228" y={y} width="80" height="10" rx="5" className="fill-hover" />)}
          <circle className="wv-led fill-teal" cx="300" cy="216" r="4" />
        </g>
        <g className="wv-zzz fill-muted font-mono" aria-hidden>
          <text x="318" y="112" fontSize="18">z</text>
          <text x="334" y="92" fontSize="24">Z</text>
        </g>
        <circle className="wv-ring fill-none stroke-teal" cx="268" cy="178" r="60" strokeWidth="1.5" />
        <circle className="wv-dot fill-fg" cx="208" cy="178" r="5" />
        <g className="wv-chip">
          <rect x="178" y="270" width="180" height="32" rx="16" className="fill-surface stroke-line" />
          <text x="268" y="291" textAnchor="middle" className="fill-fg font-mono" fontSize="13">Woke in {WAKE_MS} ms</text>
        </g>
      </svg>
    </div>
  );
}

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
    <ul className="space-y-1" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}>
      {LINES.map((l, k) => (
        <li key={l} className={cn("text-xl tracking-[-0.6px] transition-opacity duration-300", reduced || k === i ? "opacity-100" : "opacity-40")}>{l}</li>
      ))}
    </ul>
  );
}

export function Hero() {
  const signedIn = useSignedIn();
  return (
    <section className="pb-24 pt-10 md:pt-16 lg:pb-40">
      <Container>
        <div className="flex justify-center">
          <Link to="/docs/storage" className="group inline-flex h-8 items-center gap-2 rounded-full bg-bg pl-1.5 pr-3 text-sm font-medium shadow-[0_0_0_1px_var(--ds-alpha-400)] transition-colors duration-150 hover:bg-hover">
            <span className="rounded-full bg-blue px-2 py-0.5 text-xs text-white">New</span>
            S3-compatible storage is here
            <span className="inline-flex items-center text-muted">Read more <ChevronRight className="size-4 transition-transform duration-150 group-hover:translate-x-0.5" strokeWidth={1.5} /></span>
          </Link>
        </div>
        <div className="mt-12 grid items-center gap-12 lg:grid-cols-[1fr_536px] lg:gap-8">
          <div>
            <h1 className={mkH1}>Ship it free.<br />It wakes in milliseconds.</h1>
            <p className={cn(mkLead, "mt-6 max-w-[560px]")}>Deploy apps, APIs and portfolio projects. Your services sleep when idle and answer the next request before anyone notices.</p>
            <div className="mt-8 flex flex-wrap gap-3">
              <Link to={signedIn ? "/" : "/signup"} className={mkBtnPrimary}>{signedIn ? "Go to dashboard" : "Deploy now"}</Link>
              <Link to="/pricing" className={mkBtnSecondary}>See pricing</Link>
            </div>
            <p className="mt-4 text-[13px] text-faint">No credit card. Custom domain included.</p>
            <div className="mt-10"><Rotator /></div>
          </div>
          <WakeVisual />
        </div>
      </Container>
    </section>
  );
}
