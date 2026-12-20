import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Activity, BookOpen, Mail, MessagesSquare, Search } from "lucide-react";
import { useDeferredValue, useMemo, useState } from "react";
import { Input } from "@/components/ui/input";
import { DOCS, GROUPS, docHref } from "@/features/docs/content";
import { cn } from "@/lib/cn";
import { Container, mkH1 } from "./layout";
import { Reveal, spotlight, stagger, usePageMeta } from "./motion";

export function HelpPage() {
  usePageMeta("Help", "Search the docs, check status or get in touch.");
  const [q, setQ] = useState("");
  const dq = useDeferredValue(q).trim().toLowerCase();
  const results = useMemo(() => (dq ? DOCS.filter((d) => `${d.title} ${d.description}`.toLowerCase().includes(dq)) : []), [dq]);
  const health = useQuery({ queryKey: ["healthz"], queryFn: async () => (await fetch("/healthz").catch(() => null))?.ok === true, retry: false, staleTime: 30_000 });
  const down = health.data === false;
  const cards = [
    { icon: BookOpen, title: "Docs", body: "Guides for every part of the platform.", to: "/docs" },
    { icon: Activity, title: "Status", body: down ? "The control plane is unreachable right now." : "All systems normal.", to: "/docs/observability" },
    { icon: Mail, title: "Contact", body: "Email us. Pro and Scale get a reply first.", href: "mailto:support@transform.example" },
    { icon: MessagesSquare, title: "Community", body: "Ask other people who deploy here.", href: "https://github.com" },
  ];
  return (
    <Container className="pb-24 pt-16 md:pt-24">
      <h1 className={mkH1}>How can we help?</h1>
      <div className="relative mt-8 max-w-xl">
        <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted" strokeWidth={1.5} aria-hidden />
        <Input aria-label="Search the docs" placeholder="Search the docs" value={q} onChange={(e) => setQ(e.target.value)} className="pl-9" />
      </div>
      {dq ? (
        <section aria-live="polite" className="mt-8 max-w-xl">
          {results.length === 0 ? <p className="text-muted">Nothing matches "{q.trim()}". Try a shorter word.</p> : (
            <ul className="divide-y divide-line border-y border-line">
              {results.map((d) => (
                <li key={d.slug}><Link to={docHref(d)} className="block py-3"><span className="font-medium">{d.title}</span><span className="ml-2 text-sm text-muted">{GROUPS.find((g) => g.id === d.group)?.title}</span>{d.description && <span className="mt-0.5 block text-sm text-muted">{d.description}</span>}</Link></li>
              ))}
            </ul>
          )}
        </section>
      ) : (
        <div className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {cards.map((c, i) => {
            const body = (
              <>
                <c.icon className={cn("size-6", c.title === "Status" && down && "text-amber")} strokeWidth={1.5} />
                <h2 className="mt-6 text-lg font-semibold tracking-[-0.4px]">{c.title}</h2>
                <p className="mt-1 text-sm text-muted">{c.body}</p>
              </>
            );
            return (
              <Reveal key={c.title} delay={stagger(i)}>
                {c.to ? <Link to={c.to} onPointerMove={spotlight} className="mk-card block h-full p-6">{body}</Link> : <a href={c.href} onPointerMove={spotlight} className="mk-card block h-full p-6">{body}</a>}
              </Reveal>
            );
          })}
        </div>
      )}
    </Container>
  );
}
