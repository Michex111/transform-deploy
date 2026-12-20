import { Marked } from "marked";

/**
 * Docs and changelog content. Pages are Markdown files in web/docs/<group>/<slug>.md (and docs/changelog/*.md), read as raw
 * text at build time. Front matter is `key: value` lines between two `---` lines.
 */
const files = import.meta.glob("../../../docs/**/*.md", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

export function parseFrontMatter(src: string): { meta: Record<string, string>; body: string } {
  const m = /^---\r?\n([\s\S]*?)\r?\n---\r?\n?([\s\S]*)$/.exec(src);
  if (!m) return { meta: {}, body: src };
  const meta: Record<string, string> = {};
  for (const line of m[1]!.split(/\r?\n/)) {
    const i = line.indexOf(":");
    if (i > 0) meta[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return { meta, body: m[2]! };
}

/** The docs groups, in navigation order (Business_strategy.md §7). */
export const GROUPS = [
  { id: "start", title: "Start" },
  { id: "run", title: "Run" },
  { id: "ship", title: "Ship" },
  { id: "observe", title: "Observe" },
  { id: "secure", title: "Secure" },
  { id: "manage", title: "Manage" },
  { id: "reference", title: "Reference" },
] as const;

export interface DocPage {
  slug: string;
  group: string;
  title: string;
  description: string;
  order: number;
  body: string;
}

const pathOf = (k: string) => /docs\/([^/]+)\/([^/]+)\.md$/.exec(k);

export const DOCS: DocPage[] = Object.entries(files)
  .flatMap(([k, src]) => {
    const m = pathOf(k);
    if (!m || m[1] === "changelog") return [];
    const { meta, body } = parseFrontMatter(src);
    return [{ slug: m[2]!, group: m[1]!, title: meta.title ?? m[2]!, description: meta.description ?? "", order: Number(meta.order ?? 100), body }];
  })
  .sort((a, b) => GROUPS.findIndex((g) => g.id === a.group) - GROUPS.findIndex((g) => g.id === b.group) || a.order - b.order || a.title.localeCompare(b.title));

export const docBySlug = (slug: string) => DOCS.find((d) => d.slug === slug);

export interface ChangelogEntry {
  id: string;
  date: string;
  title: string;
  tag: string;
  body: string;
}

export const CHANGELOG: ChangelogEntry[] = Object.entries(files)
  .flatMap(([k, src]) => {
    const m = /docs\/changelog\/([^/]+)\.md$/.exec(k);
    if (!m) return [];
    const { meta, body } = parseFrontMatter(src);
    return [{ id: m[1]!, date: meta.date ?? "", title: meta.title ?? m[1]!, tag: meta.tag ?? "", body }];
  })
  .sort((a, b) => b.date.localeCompare(a.date) || b.id.localeCompare(a.id));

export interface TocItem {
  id: string;
  text: string;
  depth: number;
}

const slugify = (s: string) => s.toLowerCase().replace(/<[^>]+>/g, "").replace(/&[a-z]+;/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
const strip = (html: string) => html.replace(/<[^>]+>/g, "").replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#39;/g, "'");

let toc: TocItem[] = [];
const md = new Marked({
  gfm: true,
  renderer: {
    heading({ tokens, depth }) {
      const html = this.parser.parseInline(tokens);
      const text = strip(html);
      const id = slugify(text);
      if (depth === 2 || depth === 3) toc.push({ id, text, depth });
      return `<h${depth} id="${id}">${html}</h${depth}>\n`;
    },
  },
});

/** Markdown to HTML, plus the h2/h3 outline for the "On this page" list. Content is ours (reviewed in the repo), not user input. */
export function renderMarkdown(src: string): { html: string; toc: TocItem[] } {
  toc = [];
  const html = md.parse(src, { async: false }) as string;
  const out = toc;
  toc = [];
  return { html, toc: out };
}

export const docHref = (d: DocPage) => `/docs/${d.slug}`;
