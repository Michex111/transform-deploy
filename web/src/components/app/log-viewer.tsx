import { useVirtualizer } from "@tanstack/react-virtual";
import { Check, ChevronDown, ChevronUp, Copy, Download, Search, TriangleAlert } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";
import { copyText } from "@/lib/copy";

export type LogLevel = "info" | "warn" | "error";
export interface LogLine {
  time: string; // already formatted, e.g. 15:03:43.181
  text: string;
  level?: LogLevel;
}

/** Classify a build line the way the viewer tints it. */
export function levelOf(text: string): LogLevel {
  if (/^\s*(warn(ing)?\b|npm warn)/i.test(text)) return "warn";
  if (/^\s*(error\b|fatal\b)|\berror TS\d+|did not complete successfully|exit (code|status) [1-9]/i.test(text)) return "error";
  return "info";
}

// Warnings and errors tint the whole row, as the build log on the reference dashboard does.
const ROW: Record<LogLevel, string> = {
  info: "",
  warn: "bg-amber/15 text-amber",
  error: "bg-red/15 text-red",
};

/** Above this many lines only the ones on screen are in the page. */
const VIRTUAL_FROM = 500;
const lineFromHash = () => Number(/^#L(\d+)$/.exec(location.hash)?.[1] ?? 0) || undefined;
const asText = (lines: LogLine[]) => lines.map((l) => `${l.time} ${l.text}`).join("\n");

function download(name: string, text: string) {
  if (typeof URL.createObjectURL !== "function") return;
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

const tool = "flex size-7 shrink-0 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg disabled:opacity-40";

export function LogViewer({ lines, className, follow, header, maxHeight = 384, filename = "build.log" }: { lines: LogLine[]; className?: string; follow?: boolean; header?: ReactNode; maxHeight?: number; filename?: string }) {
  const [query, setQuery] = useState("");
  const [matchesOnly, setMatchesOnly] = useState(true);
  const [match, setMatch] = useState(0); // which match the arrows are on
  const [linked, setLinked] = useState(lineFromHash);
  const [copied, setCopied] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(!lineFromHash());
  const find = useRef<HTMLInputElement>(null);

  const q = query.trim().toLowerCase();
  // Each row keeps its line number in the whole log, which is what a link names.
  const numbered = useMemo(() => lines.map((l, i) => ({ ...l, n: i + 1, hit: !!q && l.text.toLowerCase().includes(q) })), [lines, q]);
  const shown = useMemo(() => (q && matchesOnly ? numbered.filter((l) => l.hit) : numbered), [numbered, q, matchesOnly]);
  const hits = useMemo(() => shown.flatMap((l, i) => (l.hit ? [i] : [])), [shown]);
  const at = hits.length ? ((match % hits.length) + hits.length) % hits.length : 0;
  const warnings = lines.filter((l) => l.level === "warn").length;
  const errors = lines.filter((l) => l.level === "error").length;

  const virtual = shown.length > VIRTUAL_FROM;
  const rows = useVirtualizer({ count: virtual ? shown.length : 0, getScrollElement: () => box.current, estimateSize: () => 20, overscan: 20 });
  const scrollTo = (index: number) => {
    stick.current = false;
    if (virtual) rows.scrollToIndex(index, { align: "center" });
    else box.current?.querySelector(`[data-row="${index}"]`)?.scrollIntoView({ block: "nearest" });
  };

  // While following, keep the newest line in view unless the reader scrolled up.
  useEffect(() => {
    const el = box.current;
    if (!follow || !el || !stick.current) return;
    if (virtual) rows.scrollToIndex(shown.length - 1, { align: "end" });
    else el.scrollTop = el.scrollHeight;
  }, [shown.length, follow, virtual, rows]);

  // Arriving on a link to a line: show it, once the line is there.
  const arrived = useRef(false);
  useEffect(() => {
    if (arrived.current || !linked || lines.length < linked) return;
    arrived.current = true;
    scrollTo(linked - 1);
  });

  function step(by: number) {
    if (!hits.length) return;
    const next = (at + by + hits.length) % hits.length;
    setMatch(next);
    scrollTo(hits[next]!);
  }

  // Ctrl/Cmd+F inside the viewer searches the log, not the page.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f" && box.current?.closest("[data-logviewer]")?.matches(":hover, :focus-within")) {
        e.preventDefault();
        find.current?.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const row = (i: number, style?: CSSProperties, ref?: (el: Element | null) => void) => {
    const l = shown[i]!;
    const current = !!q && hits[at] === i;
    return (
      <div key={l.n} ref={ref} data-index={i} data-row={i} id={`L${l.n}`} style={style} className={cn("flex gap-3 px-4", ROW[l.level ?? "info"], l.hit && !matchesOnly && "bg-blue/10", current && hits.length > 1 && "shadow-[inset_2px_0_0_var(--ds-blue-700)]", linked === l.n && "bg-blue/20")}>
        <a
          href={`#L${l.n}`}
          aria-label={`Link to line ${l.n}`}
          className="num w-9 shrink-0 select-none text-right text-faint hover:text-fg"
          onClick={(e) => {
            e.preventDefault();
            history.replaceState(history.state, "", `#L${l.n}`);
            arrived.current = true;
            setLinked(l.n);
          }}
        >
          {l.n}
        </a>
        <time className="num shrink-0 text-[var(--ds-log-time)]">{l.time}</time>
        <span className="min-w-0 whitespace-pre-wrap break-words">{l.text}</span>
      </div>
    );
  };

  return (
    <div data-logviewer className={cn("overflow-hidden bg-surface", className)}>
      <div className="flex min-h-12 flex-wrap items-center gap-x-3 gap-y-2 border-b border-line px-4 py-2 text-sm">
        <button
          aria-label="Copy log"
          className={tool}
          onClick={() => {
            void copyText(asText(lines)).then((ok) => {
              if (!ok) return;
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            });
          }}
        >
          {copied ? <Check className="size-4" strokeWidth={1.5} /> : <Copy className="size-4" strokeWidth={1.5} />}
        </button>
        <button aria-label="Download log" className={tool} disabled={!lines.length} onClick={() => download(filename, asText(lines))}>
          <Download className="size-4" strokeWidth={1.5} />
        </button>
        <span className="num text-muted">{lines.length} lines</span>
        {header}
        {(warnings > 0 || errors > 0) && (
          <span className="inline-flex h-6 items-center gap-1.5 rounded-full px-2 text-xs shadow-[0_0_0_1px_var(--ds-alpha-400)]">
            <TriangleAlert className={cn("size-3.5", errors ? "text-red" : "text-amber")} strokeWidth={1.5} />
            <span className="num">{warnings + errors}</span>
          </span>
        )}
        <div className="ml-auto flex max-w-full flex-wrap items-center gap-2">
          {q && (
            <>
              <label className="flex items-center gap-1.5 text-xs text-muted">
                <input type="checkbox" checked={matchesOnly} onChange={(e) => { setMatchesOnly(e.target.checked); setMatch(0); }} /> Matches only
              </label>
              <span role="status" className="num text-xs text-muted">{hits.length ? `${at + 1} of ${hits.length}` : "0 matches"}</span>
              <button aria-label="Previous match" className={tool} disabled={!hits.length} onClick={() => step(-1)}><ChevronUp className="size-4" strokeWidth={1.5} /></button>
              <button aria-label="Next match" className={tool} disabled={!hits.length} onClick={() => step(1)}><ChevronDown className="size-4" strokeWidth={1.5} /></button>
            </>
          )}
          <label className="flex h-8 w-64 max-w-full items-center gap-2 rounded-md bg-bg px-2 shadow-[0_0_0_1px_var(--ds-alpha-400)] focus-within:shadow-[0_0_0_1px_var(--ds-blue-700)]">
            <Search className="size-4 text-faint" strokeWidth={1.5} />
            <input
              ref={find}
              aria-label="Find in logs"
              placeholder="Find in logs"
              value={query}
              onChange={(e) => { setQuery(e.target.value); setMatch(0); }}
              onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); step(e.shiftKey ? -1 : 1); } }}
              className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint"
            />
            <Kbd>Ctrl F</Kbd>
          </label>
        </div>
      </div>
      <div
        ref={box}
        role="log"
        aria-live={follow ? "polite" : "off"}
        style={{ maxHeight }}
        className="overflow-auto py-1 font-mono text-sm leading-5"
        onScroll={(e) => {
          const el = e.currentTarget;
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
        }}
      >
        {virtual ? (
          <div className="relative" style={{ height: rows.getTotalSize() }}>
            {rows.getVirtualItems().map((v) => row(v.index, { position: "absolute", top: 0, left: 0, right: 0, transform: `translateY(${v.start}px)` }, rows.measureElement))}
          </div>
        ) : (
          shown.map((_, i) => row(i))
        )}
        {shown.length === 0 && <div className="px-4 py-6 text-center font-sans text-muted">{lines.length ? "No matching lines" : "Waiting for output…"}</div>}
      </div>
    </div>
  );
}
