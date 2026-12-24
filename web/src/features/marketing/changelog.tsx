import { useMemo } from "react";
import { CHANGELOG, renderMarkdown } from "@/features/docs/content";
import { Container, mkH1 } from "./layout";
import { Reveal, stagger, usePageMeta } from "./motion";

const fmt = (iso: string) => {
  const d = new Date(`${iso}T00:00:00Z`);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString("en-US", { year: "numeric", month: "long", day: "numeric", timeZone: "UTC" });
};

export function ChangelogPage() {
  usePageMeta("Changelog", "What shipped on Transform, newest first.");
  const entries = useMemo(() => CHANGELOG.map((e) => ({ ...e, html: renderMarkdown(e.body).html })), []);
  return (
    <Container className="pb-24 pt-16 md:pt-24">
      <h1 className={mkH1}>Changelog</h1>
      <p className="mt-4 max-w-xl text-lg text-muted">New features and fixes, newest first.</p>
      <ol className="mt-16 space-y-16">
        {entries.map((e, i) => (
          <li key={e.id} id={e.id} className="scroll-mt-24">
            <Reveal delay={stagger(Math.min(i, 3))} as="article" className="grid gap-4 md:grid-cols-[200px_1fr] md:gap-12">
              <div className="text-sm text-muted"><time dateTime={e.date}>{fmt(e.date)}</time></div>
              <div className="max-w-[720px]">
                <div className="flex items-center gap-3">
                  <h2 className="text-2xl font-semibold tracking-[-0.96px]">{e.title}</h2>
                  {e.tag && <span className="rounded-full bg-hover px-2 py-0.5 text-xs text-muted">{e.tag}</span>}
                </div>
                <div className="td-prose mt-3" dangerouslySetInnerHTML={{ __html: e.html }} />
              </div>
            </Reveal>
          </li>
        ))}
      </ol>
    </Container>
  );
}
