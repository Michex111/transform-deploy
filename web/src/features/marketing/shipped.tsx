import { Link } from "@tanstack/react-router";
import { ArrowRight, Bot, Copy, KeyRound, ShieldCheck } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { CHANGELOG, type ChangelogEntry } from "@/features/docs/content";
import { cn } from "@/lib/cn";
import { Container, mkH2, mkSection } from "./layout";
import { Reveal, spotlight, stagger, useCanAnimate, useInView } from "./motion";

/** The first sentence of a changelog body, without Markdown. */
export function summary(body: string): string {
  const plain = body.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1").replace(/[*`_]/g, "").replace(/\s+/g, " ").trim();
  const m = /^(.+?[.!?])(\s|$)/.exec(plain);
  return m ? m[1]! : plain;
}

const fmt = (iso: string) => {
  const d = new Date(`${iso}T00:00:00Z`);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
};

/** Lights one of `n` items at a time, every `ms`, while on screen. Returns -1 when it cannot animate. */
function useCycle(n: number, ms: number): [(el: HTMLDivElement | null) => void, number] {
  const canAnimate = useCanAnimate();
  const [ref, inView] = useInView<HTMLDivElement>({ once: false, margin: "0px" });
  const [i, setI] = useState(0);
  useEffect(() => {
    if (!canAnimate || !inView) return;
    const t = setInterval(() => setI((x) => (x + 1) % n), ms);
    return () => clearInterval(t);
  }, [canAnimate, inView, n, ms]);
  return [ref, canAnimate ? i : -1];
}

/* -- one visual per changelog tag. Decorative: the card's text carries the meaning. ---------------------------------------- */
function StorageArt() {
  return (
    <div className="absolute inset-x-6 top-6 sm:left-auto sm:right-8 sm:top-8 sm:w-[min(420px,62%)]">
      <div className="mk-card overflow-hidden shadow-[0_24px_60px_-30px_rgb(0_0_0/0.6)]">
        <div className="flex h-10 items-center gap-2 border-b border-line px-4 text-sm"><KeyRound className="size-4 text-teal" strokeWidth={1.75} />Access keys</div>
        <div className="space-y-3 p-4 font-mono text-xs">
          {[["S3_ENDPOINT", "https://your-store-endpoint"], ["ACCESS_KEY_ID", "••••••••••••"], ["SECRET_ACCESS_KEY", ""]].map(([k, v]) => (
            <div key={k} className="flex items-center justify-between gap-4">
              <span className="text-faint">{k}</span>
              {v ? <span className="truncate text-muted">{v}</span> : <span className="rs-shimmer h-3.5 w-40 rounded" />}
            </div>
          ))}
          <div className="flex items-center justify-between border-t border-line pt-3">
            <span className="text-faint">Shown once</span>
            <span className="inline-flex items-center gap-1.5 rounded-full bg-hover px-2.5 py-1 text-[11px] text-fg"><Copy className="size-3" strokeWidth={1.75} />.env.local</span>
          </div>
        </div>
      </div>
    </div>
  );
}

function SandboxArt() {
  const N = 24;
  const [ref, lit] = useCycle(N, 260);
  return (
    <div ref={ref} className="absolute -right-24 -top-28 h-[420px] w-[520px] sm:-right-10">
      <div className="rs-iso grid grid-cols-6 gap-3">
        {Array.from({ length: N }, (_, i) => (
          <div key={i} className="rs-win h-14 rounded-md p-1.5" data-lit={lit === -1 ? i === 9 : i === lit || i === (lit + 7) % N}>
            <div className="flex gap-0.5">{[0, 1, 2].map((k) => <span key={k} className="size-1 rounded-full bg-[var(--ds-alpha-400)]" />)}</div>
          </div>
        ))}
      </div>
      <span className="absolute bottom-24 left-36 inline-flex items-center gap-1.5 rounded-full bg-surface px-3 py-1.5 text-xs shadow-[0_0_0_1px_var(--ds-alpha-400),0_8px_24px_-8px_rgb(0_0_0/0.5)]">
        <Bot className="size-3.5 text-teal" strokeWidth={1.75} />Copy prompt for agent
      </span>
    </div>
  );
}

function WakeArt() {
  const bars = [0.42, 0.36, 0.5, 0.4, 0.46, 0.38, 0.44, 0.4];
  return (
    <div className="absolute inset-x-6 top-10 sm:inset-x-8" style={{ height: 110 }}>
      <div className="flex h-full items-end gap-2">
        {bars.map((h, i) => (
          <div key={i} className="flex h-full flex-1 items-end gap-0.5">
            <div className="flex-1 rounded-sm bg-teal/70" style={{ height: `${h * 100}%` }} />
            <div className="flex-1 rounded-sm bg-[var(--ds-alpha-400)]" style={{ height: `${h * 170}%` }} />
          </div>
        ))}
      </div>
      <span className="absolute -top-6 right-0 flex gap-3 font-mono text-[10px] text-faint"><span className="flex items-center gap-1"><i className="size-1.5 rounded-sm bg-teal/70" />p50</span><span className="flex items-center gap-1"><i className="size-1.5 rounded-sm bg-[var(--ds-alpha-400)]" />p95</span></span>
    </div>
  );
}

function SpendArt() {
  return (
    <div className="absolute inset-x-6 top-8 space-y-4 sm:inset-x-8">
      <div className="flex items-center justify-between text-sm">
        <span>Spend limit</span>
        <span className="relative inline-flex h-5 w-9 items-center rounded-full bg-teal"><span className="absolute right-0.5 size-4 rounded-full bg-white shadow" /></span>
      </div>
      <div className="h-2 overflow-hidden rounded-full bg-hover"><div className="h-full w-[72%] rounded-full bg-gradient-to-r from-teal/60 to-teal" /></div>
      <p className="text-xs text-faint">Pauses at the limit. Never a surprise bill.</p>
    </div>
  );
}

function FirewallArt() {
  const rows: [string, string, boolean][] = [["Path", "/wp-admin/*", false], ["IP", "203.0.113.7", false], ["User agent", "contains scanner", false], ["Path", "/api/*", true]];
  const [ref, lit] = useCycle(rows.length, 1100);
  return (
    <div ref={ref} className="absolute inset-x-6 top-7 space-y-1.5 sm:inset-x-8">
      {rows.map(([k, v, allow], i) => (
        <div key={i} className={cn("flex items-center justify-between rounded-md px-2.5 py-1.5 font-mono text-[11px] transition-colors duration-300", i === lit ? "bg-hover" : "bg-transparent")}>
          <span><span className="text-faint">{k}</span> <span className="text-muted">{v}</span></span>
          <span className={cn("rounded px-1.5 py-0.5", allow ? "bg-teal/15 text-teal" : "bg-red/15 text-red")}>{allow ? "Allow" : "Deny"}</span>
        </div>
      ))}
    </div>
  );
}

const ART: Record<string, () => ReactNode> = { Storage: StorageArt, Sandboxes: SandboxArt, Compute: WakeArt, Account: SpendArt, Firewall: FirewallArt };
/** Bento spans for the five newest entries: a wide lead card, a tall partner, then three. */
const SPAN = ["md:col-span-4 min-h-[440px]", "md:col-span-2 min-h-[440px]", "md:col-span-2 min-h-[380px]", "md:col-span-2 min-h-[380px]", "md:col-span-2 min-h-[380px]"];

function ShippedCard({ e, i }: { e: ChangelogEntry; i: number }) {
  const Art = ART[e.tag] ?? (() => <ShieldCheck className="absolute left-8 top-8 size-10 text-faint" strokeWidth={1} />);
  return (
    <Reveal delay={stagger(i)} className={SPAN[i] ?? "md:col-span-2 min-h-[360px]"}>
      <Link to="/changelog" hash={e.id} onPointerMove={spotlight} className="rs-card mk-card group relative flex h-full flex-col justify-end overflow-hidden p-6 sm:p-8">
        <div aria-hidden className="pointer-events-none absolute inset-0 [mask-image:linear-gradient(to_bottom,#000_45%,transparent_70%)]"><Art /></div>
        <div className="relative">
          <p className="font-mono text-[11px] uppercase tracking-[0.06em] text-faint">{e.tag} · <time dateTime={e.date}>{fmt(e.date)}</time></p>
          <h3 className="mt-2 flex items-center gap-2 text-2xl font-semibold tracking-[-0.96px]">
            {e.title}
            <ArrowRight className="size-4 shrink-0 -translate-x-1 text-faint opacity-0 transition-all duration-200 group-hover:translate-x-0 group-hover:opacity-100" strokeWidth={1.75} />
          </h3>
          <p className="mt-2 max-w-md text-muted">{summary(e.body)}</p>
        </div>
      </Link>
    </Reveal>
  );
}

/** The changelog is part of the pitch (Business_strategy.md §2): the five newest entries as a bento grid. */
export function RecentlyShipped() {
  const entries = CHANGELOG.slice(0, 5);
  if (entries.length === 0) return null;
  return (
    <section className={cn(mkSection, "border-t border-line")} id="shipped">
      <Container>
        <Reveal className="flex flex-wrap items-end justify-between gap-4">
          <h2 className={cn(mkH2, "max-w-3xl")}>Recently shipped</h2>
          <Link to="/changelog" className="inline-flex items-center gap-1 text-base text-muted transition-colors duration-150 hover:text-fg">Read the changelog <ArrowRight className="size-4" strokeWidth={1.5} /></Link>
        </Reveal>
        <div className="mt-12 grid gap-4 md:grid-cols-6 lg:mt-16">
          {entries.map((e, i) => <ShippedCard key={e.id} e={e} i={i} />)}
        </div>
      </Container>
    </section>
  );
}
