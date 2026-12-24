import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, GitBranch, RotateCcw, Server, X } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { CopyButton } from "@/components/ui/copy-button";
import { cn } from "@/lib/cn";
import { GridBackdrop, NumberTicker } from "./effects";
import { WAKE_MS } from "./hero";
import { Container, mkH2, mkLead, mkSection, PRODUCTS, useSignedIn } from "./layout";
import { PlanCards, mkBtnPrimary } from "./plan-cards";
import { Reveal, spotlight, stagger, useCanAnimate, useInView, usePhaseLoop } from "./motion";

/* -- shared proof layout ------------------------------------------------------------------------------------------------ */
function FeatureLinks({ items }: { items: { label: string; to: string }[] }) {
  return (
    <ul className="divide-y divide-line border-y border-line">
      {items.map((i) => (
        <li key={i.label}>
          <Link to={i.to} className="group flex h-12 items-center justify-between text-[15px] transition-colors duration-150 hover:text-muted">
            {i.label}<ArrowRight className="size-4 text-faint transition-transform duration-150 group-hover:translate-x-1 group-hover:text-fg" strokeWidth={1.5} />
          </Link>
        </li>
      ))}
    </ul>
  );
}

/**
 * Vercel-style proof: a big headline and lead, then a wide visual on a soft glow with a narrow column beside it holding
 * one number and the docs links.
 */
function Proof({ id, title, lead, visual, stat, note, links }: { id: string; title: string; lead: string; visual: ReactNode; stat: ReactNode; note: string; links: { label: string; to: string }[] }) {
  return (
    <section className={cn(mkSection, "border-t border-line")} id={id}>
      <Container>
        <Reveal className="max-w-3xl">
          <h2 className={mkH2}>{title}</h2>
          <p className={cn(mkLead, "mt-6")}>{lead}</p>
        </Reveal>
        <div className="mt-12 grid gap-8 lg:mt-16 lg:grid-cols-[minmax(0,1fr)_320px] lg:gap-12">
          <Reveal delay={stagger(1)} className="mk-panel p-3 sm:p-8 lg:p-10">
            <div aria-hidden className="mk-dots absolute inset-0 -z-10 [mask-image:radial-gradient(70%_60%_at_50%_45%,#000,transparent)]" />
            {visual}
          </Reveal>
          <Reveal delay={stagger(2)} className="flex flex-col justify-between gap-10">
            <div>
              <div className="text-6xl font-[450] tracking-[-3px] tabular-nums md:text-7xl">{stat}</div>
              <p className="mt-3 text-muted">{note}</p>
            </div>
            <div>
              <p className="mb-2 font-mono text-xs uppercase tracking-[0.08em] text-faint">Features</p>
              <FeatureLinks items={links} />
            </div>
          </Reveal>
        </div>
      </Container>
    </section>
  );
}

/* -- proof 1: sleep and wake -------------------------------------------------------------------------------------------- */
const TL_BEFORE = [40, 70, 100, 130, 160];
const TL_AFTER = [430, 460, 490, 520];
const TL_PATH = "M20 196 L40 191 L60 195 L80 189 L100 194 L120 190 L140 195 L160 191 L182 197 L190 204 L398 204 L401 64 L414 196 L430 190 L450 195 L470 189 L490 194 L510 191 L540 195";

/** Response time over an hour: steady traffic, a quiet stretch where the service sleeps, and one spike where it wakes. */
export function WakeTimeline() {
  const [ref, inView] = useInView<HTMLDivElement>();
  return (
    <div ref={ref} data-in={inView} className="tl relative">
      <svg viewBox="0 0 560 260" className="h-auto w-full overflow-visible" role="img" aria-label={`Requests arrive, the service sleeps while idle, and the next request wakes it in ${WAKE_MS} milliseconds`}>
        <defs>
          <linearGradient id="tl-fill" x1="0" x2="0" y1="0" y2="1">
            <stop offset="0%" stopColor="var(--ds-teal-700)" stopOpacity="0.35" />
            <stop offset="100%" stopColor="var(--ds-teal-700)" stopOpacity="0" />
          </linearGradient>
          <pattern id="tl-hatch" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <line x1="0" y1="0" x2="0" y2="8" className="tl-hatch" strokeWidth="2" />
          </pattern>
          <clipPath id="tl-clip"><rect x="20" y="0" width="520" height="260" /></clipPath>
        </defs>
        {[64, 110, 157].map((y) => <line key={y} x1="20" x2="540" y1={y} y2={y} stroke="var(--ds-alpha-200)" strokeDasharray="2 4" />)}
        <rect x="190" y="40" width="208" height="164" fill="url(#tl-hatch)" />
        <rect x="190" y="40" width="208" height="164" fill="none" stroke="var(--ds-alpha-200)" />
        <text x="294" y="126" textAnchor="middle" className="fill-faint font-mono" fontSize="12">asleep · no requests</text>
        <line x1="20" y1="204" x2="540" y2="204" stroke="var(--ds-alpha-400)" />
        <path d={`${TL_PATH} L540 204 L20 204 Z`} fill="url(#tl-fill)" />
        <path d={TL_PATH} pathLength="1" className="mk-line fill-none stroke-teal" strokeWidth="2" strokeLinejoin="round" />
        <circle cx="401" cy="64" r="4" className="fill-teal" />
        <circle cx="401" cy="64" r="10" className="fill-none stroke-teal" strokeOpacity="0.4" />
        <g>
          <rect x="418" y="46" width="64" height="24" rx="12" className="fill-surface" stroke="var(--ds-alpha-400)" />
          <text x="450" y="62" textAnchor="middle" className="fill-fg font-mono" fontSize="12">{WAKE_MS} ms</text>
        </g>
        {[...TL_BEFORE, 400, ...TL_AFTER].map((x, i) => (
          <circle key={x} cx={x} cy="226" r="3.5" className={cn("mk-dot", x === 400 ? "fill-teal" : "fill-muted")} style={{ ["--d" as string]: `${i * 40}ms` }} />
        ))}
        <g clipPath="url(#tl-clip)"><line className="tl-cursor" x1="20" x2="20" y1="40" y2="204" stroke="var(--ds-alpha-400)" /></g>
        <g className="fill-faint font-mono" fontSize="11"><text x="20" y="254">0</text><text x="280" y="254" textAnchor="middle">30 min</text><text x="540" y="254" textAnchor="end">60 min</text></g>
      </svg>
    </div>
  );
}

type Tone = "teal" | "muted" | "faint";
type LogLine = { id: number; t: string; text: string; tone: Tone };
const REQS = ["GET /api/projects  200", "GET /assets/app.js  200", "POST /api/session  201", "GET /api/me  200"];
const MON_PHASES = [["sleep", 3200], ["wake", 600], ["ready", 4600]] as const;
const MON_STATUS = { sleep: ["Asleep", "bg-[var(--ds-gray-600)]"], wake: ["Waking", "bg-amber"], ready: ["Ready", "bg-teal"] } as const;
const clock = (s: number) => `14:${String(2 + Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
const STILL_LOG: LogLine[] = [
  { id: 4, t: clock(43), text: REQS[0]!, tone: "muted" },
  { id: 3, t: clock(42), text: REQS[1]!, tone: "muted" },
  { id: 2, t: clock(41), text: `GET /  200  woke in ${WAKE_MS} ms`, tone: "teal" },
  { id: 1, t: clock(5), text: "idle, sleeping", tone: "faint" },
];

/** A service's page in miniature: status that sleeps and wakes, the response-time chart, and a request log that streams. */
export function ServiceMonitor() {
  const canAnimate = useCanAnimate();
  const [ref, inView] = useInView<HTMLDivElement>({ once: false, margin: "0px" });
  const run = canAnimate && inView;
  const phase = usePhaseLoop(MON_PHASES, run, "ready");
  const [log, setLog] = useState<LogLine[]>(STILL_LOG);
  const seq = useRef({ id: 10, s: 50 });
  useEffect(() => {
    if (!run) return;
    const push = (text: string, tone: Tone, gap = 1) => {
      const q = seq.current;
      q.id += 1;
      q.s = (q.s + gap) % 3600;
      setLog((l) => [{ id: q.id, t: clock(q.s), text, tone }, ...l].slice(0, 4));
    };
    if (phase === "sleep") push("idle, sleeping", "faint", 40);
    if (phase !== "ready") return;
    push(`GET /  200  woke in ${WAKE_MS} ms`, "teal", 9);
    let k = 0;
    const t = setInterval(() => push(REQS[k++ % REQS.length]!, "muted"), 900);
    return () => clearInterval(t);
  }, [phase, run]);
  const [label, dot] = MON_STATUS[phase];
  return (
    <div ref={ref} className="mk-card overflow-hidden shadow-[0_24px_60px_-30px_rgb(0_0_0/0.6)]">
      <div className="flex h-12 items-center justify-between border-b border-line px-4">
        <div className="flex items-center gap-2.5 text-sm">
          <span className="grid size-6 place-items-center rounded-md bg-hover"><Server className="size-3.5" strokeWidth={1.75} /></span>
          <span className="font-medium">api</span>
          <span className="text-faint">production</span>
        </div>
        <span className="sm-pill inline-flex h-6 items-center gap-1.5 rounded-full bg-hover px-2.5 text-xs" aria-hidden>
          <span className={cn("size-1.5 rounded-full transition-colors duration-300", dot)} />{label}
        </span>
      </div>
      <div className="px-4 pb-2 pt-5 sm:px-6">
        <div className="mb-2 flex items-center justify-between font-mono text-[11px] uppercase tracking-[0.06em] text-faint"><span>Response time</span><span>Last 60 min</span></div>
        <WakeTimeline />
      </div>
      <ul aria-hidden className="h-[124px] overflow-hidden border-t border-line px-4 py-2 font-mono text-xs leading-7 sm:px-6">
        <AnimatePresence initial={false}>
          {log.map((l) => (
            <motion.li key={l.id} layout initial={{ opacity: 0, y: -10 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} transition={{ duration: 0.3, ease: [0.22, 1, 0.36, 1] }} className="flex gap-4">
              <span className="text-faint">{l.t}</span>
              <span className={cn("whitespace-pre", l.tone === "teal" ? "text-teal" : l.tone === "faint" ? "text-faint" : "text-muted")}>{l.text}</span>
            </motion.li>
          ))}
        </AnimatePresence>
      </ul>
    </div>
  );
}

export function ProofSleep() {
  return (
    <Proof
      id="sleep"
      title="Sleeps for free. Wakes in milliseconds."
      lead="Idle services sleep, so a free plan can afford them. The next request wakes the service while the edge holds it."
      visual={<ServiceMonitor />}
      stat={<><NumberTicker value={WAKE_MS} /><span className="ml-1 text-4xl tracking-[-1.5px] text-muted">ms</span></>}
      note="median wake"
      links={[{ label: "How sleep and wake works", to: "/docs/sleep-and-wake" }, { label: "Watch wake times in Observability", to: "/docs/observability" }, { label: "Keep a service always on", to: "/docs/sleep-and-wake" }]}
    />
  );
}

/* -- proof 2: only what changed deploys --------------------------------------------------------------------------------- */
const SCRIPT = ["› Found 3 services in transform.yaml", "› api: building (services/api/server.ts matched services/api/**)", "› web: skipped, no watched changes", "› docs: skipped, no watched changes", "✓ api ready in 41s"];
const CMD = "git push origin main";

/** Types the command at 35ms a character, then prints a line every 380ms. Plays when it scrolls into view; finished at once otherwise. */
function useScript() {
  const animate = useCanAnimate();
  const [ref, inView] = useInView<HTMLDivElement>();
  const [run, setRun] = useState(0);
  const [typed, setTyped] = useState(animate ? 0 : CMD.length);
  const [lines, setLines] = useState(animate ? 0 : SCRIPT.length);
  useEffect(() => {
    if (!animate || !inView) return;
    setTyped(0);
    setLines(0);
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
          if (k < SCRIPT.length) t = setTimeout(next, k === 1 ? 500 : k === 4 ? 1400 : 380);
        };
        t = setTimeout(next, 300);
      }
    };
    t = setTimeout(typeNext, 400);
    return () => clearTimeout(t);
  }, [animate, inView, run]);
  return { ref, typed, lines, done: typed >= CMD.length && lines >= SCRIPT.length, animate, replay: () => setRun((r) => r + 1) };
}

type Svc = { name: string; path: string; state: "waiting" | "queued" | "building" | "ready" | "skipped" };
function ServiceCard({ s }: { s: Svc }) {
  const badge = {
    waiting: ["Waiting", "text-faint"],
    queued: ["Queued", "text-faint"],
    building: ["Building", "text-amber"],
    ready: ["Ready", "text-teal"],
    skipped: ["Skipped", "text-faint"],
  }[s.state];
  return (
    <div className={cn("mk-card p-3 transition-opacity duration-500 sm:p-4", s.state === "skipped" && "opacity-60")}>
      <div className="flex items-center justify-between gap-2">
        <span className="font-mono text-sm">{s.name}</span>
        <span className={cn("inline-flex items-center gap-1.5 text-xs", badge[1])}>
          {s.state === "building" && <span className="mk-spinner inline-block size-3 rounded-full border border-current border-t-transparent" />}
          {s.state === "ready" && <Check className="size-3.5" strokeWidth={2} />}
          {badge[0]}
        </span>
      </div>
      <p className="mt-1 truncate font-mono text-[11px] text-faint">{s.path}</p>
      <div className="mt-3 h-6">
        {s.state === "building" && <div className="df-bar mt-2.5 h-1 overflow-hidden rounded-full bg-hover"><i /></div>}
        {s.state === "ready" && <span className="inline-flex h-6 max-w-full items-center truncate rounded-full bg-hover px-2.5 font-mono text-[11px] text-fg animate-[td-pop-in_200ms_var(--td-ease-out)]">api.your-name.transform.app</span>}
        {s.state === "skipped" && <span className="text-[11px] text-faint">No watched changes</span>}
      </div>
    </div>
  );
}

/** A push runs through the terminal, then fans out on wires to the three services: one builds, two say why they skipped. */
export function DeployFlow() {
  const { ref, typed, lines, done, animate, replay } = useScript();
  const stage = lines < 2 ? "idle" : lines < SCRIPT.length ? "build" : "ready";
  const svcs: Svc[] = [
    { name: "api", path: "services/api", state: lines < 1 ? "waiting" : lines < 2 ? "queued" : lines < SCRIPT.length ? "building" : "ready" },
    { name: "web", path: "services/web", state: lines < 3 ? "waiting" : "skipped" },
    { name: "docs", path: "services/docs", state: lines < 4 ? "waiting" : "skipped" },
  ];
  return (
    <div ref={ref} className="df" data-stage={stage}>
      <div className="mk-card overflow-hidden shadow-[0_24px_60px_-30px_rgb(0_0_0/0.6)]" role="group" aria-label="A push to GitHub deploys only the api service">
        <div className="flex h-10 items-center justify-between border-b border-line px-4">
          <div className="flex gap-1.5"><span className="size-2.5 rounded-full bg-active" /><span className="size-2.5 rounded-full bg-active" /><span className="size-2.5 rounded-full bg-active" /></div>
          <span className="inline-flex items-center gap-1.5 font-mono text-[11px] text-faint"><GitBranch className="size-3" strokeWidth={1.75} />main</span>
          {animate ? (
            <button type="button" onClick={replay} disabled={!done} className="grid size-6 place-items-center rounded-md text-faint transition-colors hover:bg-hover hover:text-fg disabled:opacity-0" aria-label="Replay the deploy">
              <RotateCcw className="size-3.5" strokeWidth={1.75} />
            </button>
          ) : <span className="size-6" />}
        </div>
        <div className="min-h-[156px] space-y-1 p-4 font-mono text-[13px] leading-5">
          <div><span className="text-faint">$ </span>{CMD.slice(0, typed)}{!done && lines === 0 && <span className="mk-caret ml-px inline-block h-4 w-[7px] translate-y-0.5 bg-fg" />}</div>
          {SCRIPT.slice(0, lines).map((l, i) => <div key={l} className={cn("truncate", l.startsWith("✓") ? "text-teal" : l.includes("skipped") ? "text-faint" : "text-muted", i === lines - 1 && animate && "animate-[td-fade-in_150ms_ease-out]")}>{l}</div>)}
        </div>
      </div>
      <svg viewBox="0 0 600 64" className="block h-auto w-full" aria-hidden>
        {[100, 300, 500].map((x, i) => {
          const d = `M300 0 C300 36 ${x} 28 ${x} 64`;
          return (
            <g key={x} fill="none">
              <path d={d} className="df-wire" strokeDasharray="3 4" />
              {i === 0 && <path d={d} pathLength={1} className="df-pulse" stroke="var(--ds-teal-700)" strokeWidth="2" strokeLinecap="round" />}
              {i === 0 && stage === "ready" && <path d={d} stroke="var(--ds-teal-700)" strokeOpacity="0.6" />}
            </g>
          );
        })}
      </svg>
      <div className="grid grid-cols-3 gap-2 sm:gap-3">{svcs.map((s) => <ServiceCard key={s.name} s={s} />)}</div>
    </div>
  );
}

export function ProofMonorepo() {
  return (
    <Proof
      id="changed"
      title="Push a monorepo. Only what changed deploys."
      lead="Each service watches its own folders. Edit one, and only that one builds. The rest say why they were skipped."
      visual={<DeployFlow />}
      stat={<>1<span className="text-faint">/3</span></>}
      note="services rebuilt by this push. The others kept running."
      links={[{ label: "Describe services in transform.yaml", to: "/docs/transform-yaml" }, { label: "Watched folders and skipped deploys", to: "/docs/deployments" }, { label: "Deploy from the command line", to: "/docs/cli" }]}
    />
  );
}

/* -- proof 3: pro features on the free plan ----------------------------------------------------------------------------- */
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

function Comparison() {
  const [ref, inView] = useInView<HTMLDivElement>();
  return (
    <div ref={ref} data-in={inView}>
      <div className="overflow-hidden rounded-xl bg-surface shadow-[0_0_0_1px_var(--ds-alpha-200),0_24px_60px_-30px_rgb(0_0_0/0.6)]">
        <table className="w-full text-left text-[15px]">
          <caption className="sr-only">Transform Hobby compared with a typical free tier</caption>
          <thead>
            <tr className="border-b border-line text-sm text-muted">
              <th scope="col" className="p-3 font-medium sm:p-5">Feature</th>
              <th scope="col" className="bg-[color-mix(in_oklab,var(--ds-teal-700)_7%,transparent)] p-3 font-medium text-fg sm:p-5">
                <span className="flex flex-wrap items-center gap-2">Transform Hobby <span className="rounded-full bg-teal/15 px-2 py-0.5 font-mono text-[11px] text-teal">$0</span></span>
              </th>
              <th scope="col" className="p-3 font-medium sm:p-5">Typical free tier</th>
            </tr>
          </thead>
          <tbody>
            {ROWS.map((r, i) => (
              <tr key={r.label} className="border-b border-line transition-colors duration-150 last:border-0 hover:bg-hover">
                <th scope="row" className="p-3 font-normal sm:p-5">{r.label}</th>
                <td className="bg-[color-mix(in_oklab,var(--ds-teal-700)_7%,transparent)] p-3 sm:p-5"><span className="inline-flex items-center gap-2"><Tick d={i * 90} />{r.ours}</span></td>
                <td className="p-3 text-muted sm:p-5"><span className="inline-flex items-center gap-2"><X className="size-4 shrink-0 text-faint" strokeWidth={1.5} aria-hidden />{r.theirs}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="mt-4 text-[13px] text-faint">"Typical" describes what free plans commonly leave out. It does not name any one company.</p>
    </div>
  );
}

export function ProofFree() {
  return (
    <Proof
      id="free"
      title="Pro features on the free plan."
      lead="The things most hosts hold back until you pay are in Hobby from day one."
      visual={<Comparison />}
      stat={<>$0</>}
      note="a month for Hobby. No card on file, so no surprise bill."
      links={[{ label: "Compare plans", to: "/pricing" }, { label: "Add a custom domain", to: "/docs/domains" }, { label: "Write firewall rules", to: "/docs/firewall" }]}
    />
  );
}

/* -- everything you need ------------------------------------------------------------------------------------------------ */
export function Everything() {
  const items = [PRODUCTS[2]!, PRODUCTS[3]!, PRODUCTS[4]!, PRODUCTS[5]!].concat([
    { id: "cdn", title: "CDN", blurb: "Cache rules, redirects and routing at the edge.", doc: "/docs/cdn", icon: PRODUCTS[0]!.icon },
    { id: "logs", title: "Logs and shell", blurb: "Search logs and open a shell in a running service.", doc: "/docs/logs-and-shell", icon: PRODUCTS[1]!.icon },
  ]);
  return (
    <section className={cn(mkSection, "border-t border-line")} id="everything">
      <Container>
        <Reveal><h2 className={cn(mkH2, "max-w-3xl")}>Everything you need to run it.</h2></Reveal>
        <Reveal delay={stagger(1)} className="mt-12 overflow-hidden rounded-2xl shadow-[0_0_0_1px_var(--ds-alpha-200)] lg:mt-16">
          <div className="grid gap-px bg-[var(--ds-alpha-200)] md:grid-cols-2 lg:grid-cols-3">
            {items.map((p) => (
              <Link key={p.id} to={p.doc} onPointerMove={spotlight} className="group relative block bg-bg p-8 transition-colors duration-200 hover:bg-surface [&:hover::before]:opacity-100 before:pointer-events-none before:absolute before:inset-0 before:opacity-0 before:transition-opacity before:duration-200 before:content-[''] before:[background:radial-gradient(320px_at_var(--x,50%)_var(--y,50%),var(--ds-alpha-200),transparent_60%)]">
                <span className="relative grid size-10 place-items-center rounded-lg bg-surface shadow-[0_0_0_1px_var(--ds-alpha-400)] transition-transform duration-300 group-hover:-translate-y-0.5">
                  <p.icon className="size-5" strokeWidth={1.5} />
                </span>
                <h3 className="relative mt-8 flex items-center gap-2 text-xl font-semibold tracking-[-0.6px]">
                  {p.title}
                  <ArrowRight className="size-4 -translate-x-1 text-faint opacity-0 transition-all duration-200 group-hover:translate-x-0 group-hover:opacity-100" strokeWidth={1.75} />
                </h3>
                <p className="relative mt-2 text-muted">{p.blurb}</p>
              </Link>
            ))}
          </div>
        </Reveal>
      </Container>
    </section>
  );
}

/* -- pricing teaser and closing call to action -------------------------------------------------------------------------- */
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
  const [ref, inView] = useInView<HTMLElement>();
  return (
    <section ref={ref} data-in={inView} className="relative isolate overflow-hidden border-t border-line pb-36 pt-32 text-center lg:pb-48 lg:pt-40">
      <GridBackdrop className="-z-10 opacity-70" />
      <div aria-hidden className="mk-horizon -z-10" />
      <Container>
        <Reveal>
          <h2 className={cn(mkH2, "mx-auto max-w-3xl")}>Deploy your next idea for free.</h2>
          <p className={cn(mkLead, "mx-auto mt-6 max-w-xl")}>Push a repo, get a URL. It sleeps when nobody is looking and wakes before anybody notices.</p>
          <div className="mt-10 flex flex-wrap items-center justify-center gap-3">
            <Link to={signedIn ? "/" : "/signup"} className={cn(mkBtnPrimary, "group")}>
              {signedIn ? "Go to dashboard" : "Deploy now"}
              <ArrowRight className="size-4 transition-transform duration-150 group-hover:translate-x-0.5" strokeWidth={1.75} />
            </Link>
            <span className="inline-flex h-10 items-center gap-1 rounded-full bg-bg/70 pl-4 pr-1 font-mono text-sm shadow-[0_0_0_1px_var(--ds-alpha-400)] backdrop-blur">
              <span className="text-faint">$</span> transform deploy
              <CopyButton value="transform deploy" label="Copy command" />
            </span>
          </div>
          <p className="mt-4 text-[13px] text-faint"><Check className="mr-1 inline size-3.5" strokeWidth={1.5} />No credit card. <Link to="/pricing" className="underline-offset-2 hover:underline">See pricing</Link></p>
        </Reveal>
      </Container>
    </section>
  );
}
