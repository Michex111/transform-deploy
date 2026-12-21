import { Check, Copy, Search, TriangleAlert } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Kbd } from "@/components/ui/kbd";
import { cn } from "@/lib/cn";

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

export function LogViewer({ lines, className, follow, header, maxHeight = 384 }: { lines: LogLine[]; className?: string; follow?: boolean; header?: ReactNode; maxHeight?: number }) {
  const [query, setQuery] = useState("");
  const [copied, setCopied] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const find = useRef<HTMLInputElement>(null);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? lines.filter((l) => l.text.toLowerCase().includes(q)) : lines;
  }, [lines, query]);
  const warnings = lines.filter((l) => l.level === "warn").length;
  const errors = lines.filter((l) => l.level === "error").length;

  // While following, keep the newest line in view unless the reader scrolled up.
  useEffect(() => {
    const el = box.current;
    if (follow && el && stick.current) el.scrollTop = el.scrollHeight;
  }, [shown.length, follow]);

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

  return (
    <div data-logviewer className={cn("overflow-hidden bg-surface", className)}>
      <div className="flex h-12 items-center gap-4 border-b border-line px-4 text-sm">
        <button
          aria-label="Copy log"
          className="flex size-7 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"
          onClick={() => {
            void navigator.clipboard?.writeText(lines.map((l) => `${l.time} ${l.text}`).join("\n"));
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          }}
        >
          {copied ? <Check className="size-4" strokeWidth={1.5} /> : <Copy className="size-4" strokeWidth={1.5} />}
        </button>
        <span className="num text-muted">{lines.length} lines</span>
        {header}
        {(warnings > 0 || errors > 0) && (
          <span className="inline-flex h-6 items-center gap-1.5 rounded-full px-2 text-xs shadow-[0_0_0_1px_var(--ds-alpha-400)]">
            <TriangleAlert className={cn("size-3.5", errors ? "text-red" : "text-amber")} strokeWidth={1.5} />
            <span className="num">{warnings + errors}</span>
          </span>
        )}
        <label className="ml-auto flex h-8 w-64 max-w-full items-center gap-2 rounded-md bg-bg px-2 shadow-[0_0_0_1px_var(--ds-alpha-400)] focus-within:shadow-[0_0_0_1px_var(--ds-blue-700)]">
          <Search className="size-4 text-faint" strokeWidth={1.5} />
          <input ref={find} aria-label="Find in logs" placeholder="Find in logs" value={query} onChange={(e) => setQuery(e.target.value)} className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint" />
          <Kbd>Ctrl F</Kbd>
        </label>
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
        {shown.map((l, i) => (
          <div key={i} className={cn("flex gap-5 px-4", ROW[l.level ?? "info"])}>
            <time className="num shrink-0 text-[var(--ds-log-time)]">{l.time}</time>
            <span className="whitespace-pre-wrap break-words">{l.text}</span>
          </div>
        ))}
        {shown.length === 0 && <div className="px-4 py-6 text-center font-sans text-muted">{lines.length ? "No matching lines" : "Waiting for output…"}</div>}
      </div>
    </div>
  );
}
