import { Link, Outlet, useParams, useRouter } from "@tanstack/react-router";
import { ArrowLeft, ArrowRight, Check, Copy, FileCode, FileText, Search } from "lucide-react";
import { useEffect, useMemo, useState, type MouseEvent } from "react";
import { Button } from "@/components/ui/button";
import { CommandMenu } from "@/components/ui/command";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";
import { copyText } from "@/lib/copy";
import { Container } from "@/features/marketing/layout";
import { usePageMeta } from "@/features/marketing/motion";
import { NotFoundPage } from "@/features/platform/error-pages";
import { DOCS, GROUPS, docBySlug, docHref, renderMarkdown } from "./content";

function DocsNav({ current, onPick }: { current?: string; onPick?: () => void }) {
  return (
    <nav aria-label="Docs" className="space-y-6 text-sm">
      {GROUPS.map((g) => {
        const pages = DOCS.filter((d) => d.group === g.id);
        if (!pages.length) return null;
        return (
          <div key={g.id}>
            <div className="mb-2 px-2 text-xs font-medium text-faint">{g.title}</div>
            <ul>
              {pages.map((d) => (
                <li key={d.slug}>
                  <Link to={docHref(d)} onClick={onPick} aria-current={d.slug === current ? "page" : undefined} className={cn("flex h-8 items-center rounded-md px-2 tracking-[var(--tracking-ui)] transition-colors duration-150", d.slug === current ? "bg-active font-medium text-fg" : "text-muted hover:text-fg")}>{d.title}</Link>
                </li>
              ))}
            </ul>
          </div>
        );
      })}
    </nav>
  );
}

/** ⌘K search over the docs titles and descriptions. */
function DocsSearch() {
  const [open, setOpen] = useState(false);
  const router = useRouter();
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
      }
    };
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);
  const entries = useMemo(() => DOCS.map((d) => ({ id: d.slug, title: d.title, subtitle: GROUPS.find((g) => g.id === d.group)?.title, icon: <FileText className="size-4 text-muted" strokeWidth={1.5} />, run: () => { setOpen(false); router.history.push(docHref(d)); } })), [router]);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)} className="flex h-9 w-full items-center gap-2 rounded-md bg-surface px-3 text-sm text-muted shadow-[0_0_0_1px_var(--ds-alpha-400)] transition-colors duration-150 hover:text-fg">
        <Search className="size-4" strokeWidth={1.5} aria-hidden />
        <span className="flex-1 text-left">Search docs</span>
        <Kbd>⌘K</Kbd>
      </button>
      <CommandMenu open={open} onOpenChange={setOpen} entries={entries} />
    </>
  );
}

export function DocsLayout() {
  const { _splat } = useParams({ strict: false }) as { _splat?: string };
  const current = _splat?.split("/")[0];
  const [mobileOpen, setMobileOpen] = useState(false);
  return (
    <Container className="flex gap-10 pb-24 pt-8">
      <aside className="sticky top-24 hidden h-[calc(100vh-7rem)] w-[260px] shrink-0 space-y-4 overflow-y-auto lg:block">
        <DocsSearch />
        <DocsNav current={current} />
      </aside>
      <div className="min-w-0 flex-1">
        <div className="mb-6 lg:hidden">
          <button type="button" aria-expanded={mobileOpen} onClick={() => setMobileOpen((o) => !o)} className="flex h-9 w-full items-center justify-between rounded-md bg-surface px-3 text-sm shadow-[0_0_0_1px_var(--ds-alpha-400)]">Docs menu<span className="text-muted">{mobileOpen ? "Close" : "Browse"}</span></button>
          {mobileOpen && <div className="mt-2 max-h-[60vh] overflow-y-auto rounded-md bg-surface p-3 shadow-card"><DocsNav current={current} onPick={() => setMobileOpen(false)} /></div>}
        </div>
        <Outlet />
      </div>
    </Container>
  );
}

/** /docs: every group with its pages. */
export function DocsIndex() {
  usePageMeta("Docs", "Guides and reference for deploying, running, observing and securing services on Transform.");
  return (
    <div className="max-w-[768px]">
      <h1 className="text-[40px] font-medium leading-[44px] tracking-[-2px]">Documentation</h1>
      <p className="mt-3 text-lg text-muted">Everything about deploying and running on Transform, grouped by what you are trying to do.</p>
      <div className="mt-10 grid gap-4 sm:grid-cols-2">
        {GROUPS.map((g) => {
          const pages = DOCS.filter((d) => d.group === g.id);
          if (!pages.length) return null;
          return (
            <section key={g.id} className="rounded-xl bg-surface p-5 shadow-card" aria-labelledby={`g-${g.id}`}>
              <h2 id={`g-${g.id}`} className="text-base font-semibold tracking-[-0.3px]">{g.title}</h2>
              <ul className="mt-3 space-y-1">
                {pages.map((d) => <li key={d.slug}><Link to={docHref(d)} className="text-sm text-muted transition-colors duration-150 hover:text-fg">{d.title}</Link></li>)}
              </ul>
            </section>
          );
        })}
      </div>
    </div>
  );
}

/** Opens in-site links through the router so the page does not reload, and scrolls to heading anchors. */
function useDocLinks() {
  const router = useRouter();
  return (e: MouseEvent<HTMLElement>) => {
    const a = (e.target as HTMLElement).closest("a");
    const href = a?.getAttribute("href");
    if (!a || !href || !href.startsWith("/") || a.target === "_blank" || e.metaKey || e.ctrlKey) return;
    e.preventDefault();
    router.history.push(href);
  };
}

/** Take the page elsewhere: its Markdown on the clipboard, or as a file of its own to read or link to. */
function PageActions({ slug }: { slug: string }) {
  const href = `/docs/${slug}.md`;
  const [state, setState] = useState<"copied" | "failed">();
  const copy = async () => {
    const page = docBySlug(slug)!;
    setState((await copyText([`# ${page.title}`, page.description, page.body.trim()].filter(Boolean).join("\n\n"))) ? "copied" : "failed");
    setTimeout(() => setState(undefined), 2000);
  };
  return (
    <span className="flex gap-1">
      <Button variant="secondary" size="sm" onClick={() => void copy()}>
        {state === "copied" ? <Check className="size-3.5" strokeWidth={1.5} /> : <Copy className="size-3.5" strokeWidth={1.5} />}
        <span aria-live="polite">{state === "copied" ? "Copied" : state === "failed" ? "Couldn't copy" : "Copy page"}</span>
      </Button>
      <Button variant="secondary" size="sm" asChild>
        <a href={href} target="_blank" rel="noreferrer"><FileCode className="size-3.5" strokeWidth={1.5} />View Markdown</a>
      </Button>
    </span>
  );
}

export function DocPageView() {
  const { _splat } = useParams({ strict: false }) as { _splat?: string };
  const slug = _splat?.split("/")[0] ?? "";
  const page = docBySlug(slug);
  const rendered = useMemo(() => (page ? renderMarkdown(page.body) : null), [page]);
  const onClick = useDocLinks();
  usePageMeta(page?.title ?? "Docs", page?.description);
  const hash = useRouter().state.location.hash;
  useEffect(() => {
    if (hash) document.getElementById(hash)?.scrollIntoView();
    else window.scrollTo(0, 0);
  }, [slug, hash]);
  if (!page || !rendered) return <NotFoundPage />;
  const i = DOCS.indexOf(page);
  const prev = DOCS[i - 1];
  const next = DOCS[i + 1];
  const group = GROUPS.find((g) => g.id === page.group)?.title;
  return (
    <div className="flex gap-10">
      <article className="min-w-0 max-w-[768px] flex-1" onClick={onClick}>
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2 text-sm text-muted">
          <span>{group}</span>
          <PageActions slug={slug} />
        </div>
        <div className="td-prose">
          <h1>{page.title}</h1>
          {page.description && <p className="text-lg text-muted">{page.description}</p>}
          <div dangerouslySetInnerHTML={{ __html: rendered.html }} className="td-prose-body space-y-4 [&>*+*]:mt-4" />
        </div>
        <div className="mt-12 flex items-center justify-between border-t border-line pt-6 text-sm">
          <Link to="/" className="text-muted transition-colors duration-150 hover:text-fg">Open the dashboard</Link>
        </div>
        <nav aria-label="Previous and next" className="mt-6 grid gap-3 sm:grid-cols-2">
          {prev ? <Link to={docHref(prev)} className="flex items-center gap-3 rounded-lg p-4 shadow-card transition-colors duration-150 hover:bg-hover"><ArrowLeft className="size-4 text-muted" strokeWidth={1.5} /><span><span className="block text-xs text-muted">Previous</span>{prev.title}</span></Link> : <span />}
          {next && <Link to={docHref(next)} className="flex items-center justify-end gap-3 rounded-lg p-4 text-right shadow-card transition-colors duration-150 hover:bg-hover"><span><span className="block text-xs text-muted">Next</span>{next.title}</span><ArrowRight className="size-4 text-muted" strokeWidth={1.5} /></Link>}
        </nav>
      </article>
      {rendered.toc.length > 0 && (
        <aside className="sticky top-24 hidden h-fit w-56 shrink-0 xl:block" aria-label="On this page">
          <div className="mb-3 text-xs font-medium text-faint">On this page</div>
          <ul className="space-y-2 text-sm">
            {rendered.toc.map((t) => <li key={t.id} className={t.depth === 3 ? "pl-3" : ""}><a href={`#${t.id}`} onClick={(e) => { e.preventDefault(); document.getElementById(t.id)?.scrollIntoView({ behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" }); }} className="text-muted transition-colors duration-150 hover:text-fg">{t.text}</a></li>)}
          </ul>
        </aside>
      )}
    </div>
  );
}
