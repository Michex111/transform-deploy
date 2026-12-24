import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";
import { Activity, BookOpen, Box, ChevronDown, Globe, HardDrive, History, LifeBuoy, Menu as MenuIcon, Moon, Rocket, ShieldCheck, Terminal, X, type LucideIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { meQuery } from "@/api/hooks";
import { GitHubMark, Wordmark } from "@/components/app/logo";
import { ThemeSegmented } from "@/components/app/theme-toggle";
import { Button, buttonVariants } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";

export interface Product {
  id: string;
  title: string;
  blurb: string;
  doc: string;
  icon: LucideIcon;
}

/** The six areas the pitch rests on. Each links to its docs page. */
export const PRODUCTS: Product[] = [
  { id: "deploy", title: "Deploy", blurb: "Push to GitHub. Only the services that changed build.", doc: "/docs/deployments", icon: Rocket },
  { id: "sleep", title: "Sleep and wake", blurb: "Idle services sleep and wake in milliseconds.", doc: "/docs/sleep-and-wake", icon: Moon },
  { id: "storage", title: "Storage", blurb: "S3-compatible blob stores with real access keys.", doc: "/docs/storage", icon: HardDrive },
  { id: "sandboxes", title: "Sandboxes", blurb: "Isolated runtimes with a shell, env vars and a timeout.", doc: "/docs/sandboxes", icon: Box },
  { id: "firewall", title: "Firewall", blurb: "Rules, rate limits and IP blocks at the edge.", doc: "/docs/firewall", icon: ShieldCheck },
  { id: "observability", title: "Observability", blurb: "Logs, metrics, traces and alerts for every service.", doc: "/docs/observability", icon: Activity },
];

const RESOURCES: { label: string; to: string; icon: LucideIcon; blurb: string }[] = [
  { label: "Docs", to: "/docs", icon: BookOpen, blurb: "Guides and reference" },
  { label: "Changelog", to: "/changelog", icon: History, blurb: "What shipped, by date" },
  { label: "Help", to: "/help", icon: LifeBuoy, blurb: "Search, status and contact" },
  { label: "Network", to: "/docs/cdn", icon: Globe, blurb: "CDN and routing" },
  { label: "Logs and shell", to: "/docs/logs-and-shell", icon: Terminal, blurb: "Debug a running service" },
];

const navLink = "inline-flex h-8 items-center gap-1 rounded-md px-1.5 text-sm font-medium tracking-[var(--tracking-ui)] text-muted transition-colors duration-150 hover:text-fg data-[state=open]:text-fg";

function useScrolled(px = 8) {
  const [s, setS] = useState(false);
  useEffect(() => {
    const on = () => setS(window.scrollY > px);
    on();
    window.addEventListener("scroll", on, { passive: true });
    return () => window.removeEventListener("scroll", on);
  }, [px]);
  return s;
}

/** Signed-in state without a redirect: a 401 just means "signed out" here. */
export function useSignedIn() {
  const q = useQuery({ ...meQuery, retry: false, staleTime: 60_000 });
  return q.isSuccess;
}

export function MarketingHeader() {
  const scrolled = useScrolled();
  const signedIn = useSignedIn();
  const [open, setOpen] = useState(false);
  return (
    <header className={cn("sticky top-0 z-40 h-16 bg-bg/80 backdrop-blur-md transition-[border-color] duration-150", "border-b", scrolled ? "border-line" : "border-transparent")}>
      <div className="mx-auto flex h-full max-w-[1280px] items-center gap-4 px-4 md:px-6">
        <Link to="/home" aria-label="Transform home" className="mr-2 inline-flex items-center text-base"><Wordmark /></Link>
        <nav aria-label="Main" className="hidden items-center gap-1 md:flex">
          <Menu>
            <MenuTrigger className={navLink}>Products <ChevronDown className="size-3.5" strokeWidth={1.5} /></MenuTrigger>
            <MenuContent align="start" className="w-[520px] p-2">
              <div className="grid grid-cols-2 gap-1">
                {PRODUCTS.map((p) => (
                  <MenuItem key={p.id} asChild className="h-auto items-start justify-start gap-3 p-3">
                    <Link to={p.doc}>
                      <p.icon strokeWidth={1.5} className="mt-0.5 !text-fg" />
                      <span className="flex flex-col"><span className="font-medium">{p.title}</span><span className="text-[13px] leading-5 text-muted">{p.blurb}</span></span>
                    </Link>
                  </MenuItem>
                ))}
              </div>
            </MenuContent>
          </Menu>
          <Menu>
            <MenuTrigger className={navLink}>Resources <ChevronDown className="size-3.5" strokeWidth={1.5} /></MenuTrigger>
            <MenuContent align="start" className="w-64">
              {RESOURCES.map((r) => (
                <MenuItem key={r.label} asChild className="justify-start gap-3">
                  <Link to={r.to}><r.icon strokeWidth={1.5} />{r.label}</Link>
                </MenuItem>
              ))}
            </MenuContent>
          </Menu>
          <Link to="/pricing" className={navLink}>Pricing</Link>
          <Link to="/docs" className={navLink}>Docs</Link>
        </nav>
        <div className="ml-auto hidden items-center gap-2 md:flex">
          {signedIn ? (
            <Link to="/" className={cn(buttonVariants({ variant: "primary" }), "px-3")}>Dashboard</Link>
          ) : (
            <>
              <Link to="/login" className={cn(buttonVariants({ variant: "ghost" }), "px-3")}>Log in</Link>
              <Link to="/signup" className={cn(buttonVariants({ variant: "primary" }), "px-3")}>Sign up</Link>
            </>
          )}
        </div>
        <Button variant="ghost" size="icon" className="ml-auto md:hidden" aria-label={open ? "Close menu" : "Open menu"} aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {open ? <X strokeWidth={1.5} /> : <MenuIcon strokeWidth={1.5} />}
        </Button>
      </div>
      {open && (
        <div className="absolute inset-x-0 top-16 max-h-[calc(100vh-64px)] overflow-y-auto border-b border-line bg-bg px-4 pb-6 pt-2 md:hidden" onClick={() => setOpen(false)}>
          <nav aria-label="Mobile" className="flex flex-col">
            {[["Pricing", "/pricing"], ["Docs", "/docs"], ["Changelog", "/changelog"], ["Help", "/help"], ...PRODUCTS.map((p) => [p.title, p.doc])].map(([label, to]) => (
              <Link key={label} to={to!} className="flex h-11 items-center border-b border-line text-base">{label}</Link>
            ))}
          </nav>
          <div className="mt-4 flex gap-2">
            {signedIn ? <Link to="/" className={cn(buttonVariants({ variant: "primary", size: "lg" }), "flex-1")}>Dashboard</Link> : (
              <>
                <Link to="/login" className={cn(buttonVariants({ size: "lg" }), "flex-1")}>Log in</Link>
                <Link to="/signup" className={cn(buttonVariants({ variant: "primary", size: "lg" }), "flex-1")}>Sign up</Link>
              </>
            )}
          </div>
        </div>
      )}
    </header>
  );
}

const colHead = "mb-3 text-xs font-medium text-faint";
const colLink = "block py-1 text-sm text-muted transition-colors duration-150 hover:text-fg";

export function MarketingFooter() {
  const health = useQuery({ queryKey: ["healthz"], queryFn: async () => (await fetch("/healthz").catch(() => null))?.ok === true, retry: false, staleTime: 30_000 });
  const down = health.data === false;
  return (
    <footer className="border-t border-line">
      <div className="mx-auto max-w-[1280px] px-4 pb-8 pt-12 md:px-6">
        <div className="grid grid-cols-2 gap-8 md:grid-cols-6">
          <div>
            <div className={colHead}>Product</div>
            {PRODUCTS.map((p) => <Link key={p.id} to={p.doc} className={colLink}>{p.title}</Link>)}
          </div>
          <div>
            <div className={colHead}>Resources</div>
            <Link to="/docs" className={colLink}>Docs</Link>
            <Link to="/docs/getting-started" className={colLink}>Guides</Link>
            <Link to="/changelog" className={colLink}>Changelog</Link>
            <Link to="/help" className={colLink}>Help</Link>
            <Link to="/docs/rest-api" className={colLink}>REST API</Link>
          </div>
          <div>
            <div className={colHead}>Plans</div>
            <Link to="/pricing" className={colLink}>Pricing</Link>
            <Link to="/pricing" hash="compare" className={colLink}>Compare plans</Link>
            <Link to="/docs/limits" className={colLink}>Limits</Link>
          </div>
          <div>
            <div className={colHead}>Company</div>
            <Link to="/home" className={colLink}>About</Link>
            <Link to="/help" className={colLink}>Contact</Link>
          </div>
          <div>
            <div className={colHead}>Legal</div>
            <Link to="/help" className={colLink}>Terms</Link>
            <Link to="/help" className={colLink}>Privacy</Link>
          </div>
          <div>
            <div className={colHead}>Social</div>
            <a href="https://github.com" className={cn(colLink, "inline-flex items-center gap-2")} target="_blank" rel="noreferrer"><GitHubMark />GitHub</a>
          </div>
        </div>
        <div className="mt-12 flex flex-wrap items-center justify-between gap-4 border-t border-line pt-6">
          <div className="flex flex-wrap items-center gap-4">
            <Wordmark className="text-sm" />
            <span role="status" className={cn("inline-flex items-center gap-2 font-mono text-xs", down ? "text-amber" : "text-blue-text")}>
              <span aria-hidden className={cn("size-1.5 rounded-full", down ? "bg-amber" : "bg-blue")} />
              {down ? "Control plane unreachable" : "All systems normal."}
            </span>
          </div>
          <ThemeSegmented />
        </div>
      </div>
    </footer>
  );
}

export function MarketingLayout() {
  return (
    <div className="min-h-screen bg-bg text-fg">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-md focus:bg-fg focus:px-3 focus:py-2 focus:text-bg">Skip to content</a>
      <MarketingHeader />
      <main id="main" tabIndex={-1} className="outline-none">
        <Outlet />
      </main>
      <MarketingFooter />
    </div>
  );
}

/** A centred 1280px band; `id` makes it an anchor target. */
export function Container({ className, ...p }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("mx-auto w-full max-w-[1280px] px-4 md:px-6", className)} {...p} />;
}

export const mkH1 = "text-[40px] leading-[44px] tracking-[-2px] md:text-[64px] md:leading-[64px] md:tracking-[-3.84px] font-normal";
export const mkH2 = "text-4xl leading-10 tracking-[-1.6px] md:text-[56px] md:leading-[60px] md:tracking-[-3.36px] font-[450]";
export const mkLead = "text-xl leading-7 md:text-2xl md:leading-8 md:tracking-[-0.96px] font-[450] text-muted";
export const mkSection = "py-24 lg:py-40";
