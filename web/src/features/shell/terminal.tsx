import "@xterm/xterm/css/xterm.css";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import { useEffect, useImperativeHandle, useRef, type Ref } from "react";

export interface TerminalHandle {
  write: (data: Uint8Array | string) => void;
  clear: () => void;
  focus: () => void;
  size: () => { cols: number; rows: number };
}

/**
 * A terminal in a box. It reports what is typed (`onData`) and its size when that changes (`onResize`), and is written to
 * through the ref. A terminal is always dark, as on vercel.com, in both themes.
 */
export function ShellTerminal({ ref, onData, onResize, label = "Terminal" }: { ref?: Ref<TerminalHandle>; onData: (s: string) => void; onResize: (cols: number, rows: number) => void; label?: string }) {
  const host = useRef<HTMLDivElement>(null);
  const term = useRef<Terminal | null>(null);
  const cb = useRef({ onData, onResize });
  cb.current = { onData, onResize };

  useEffect(() => {
    // xterm measures characters itself, so it needs the real font stack, not a CSS variable.
    const family = getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim() || "ui-monospace, Menlo, monospace";
    const t = new Terminal({
      cursorBlink: true,
      fontFamily: family,
      fontSize: 13,
      lineHeight: 1.3,
      scrollback: 5000,
      theme: { background: "#0a0a0a", foreground: "#ededed", cursor: "#ededed", selectionBackground: "#3d3d3d" },
    });
    const fit = new FitAddon();
    t.loadAddon(fit);
    t.open(host.current!);
    term.current = t;
    const safeFit = () => {
      try {
        fit.fit();
      } catch {
        /* the box has no size yet */
      }
    };
    safeFit();
    // Measure again once the web font is in, or the columns stay as wide as the fallback font's.
    void document.fonts?.load(`13px ${family.split(",")[0]}`).then(() => {
      if (term.current !== t) return;
      t.options.fontFamily = family;
      safeFit();
    });
    const d1 = t.onData((s) => cb.current.onData(s));
    const d2 = t.onResize(({ cols, rows }) => cb.current.onResize(cols, rows));
    const ro = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(safeFit);
    ro?.observe(host.current!);
    return () => {
      ro?.disconnect();
      d1.dispose();
      d2.dispose();
      t.dispose();
      term.current = null;
    };
  }, []);

  useImperativeHandle(ref, () => ({
    write: (d) => term.current?.write(d),
    clear: () => term.current?.reset(),
    focus: () => term.current?.focus(),
    size: () => ({ cols: term.current?.cols ?? 80, rows: term.current?.rows ?? 24 }),
  }), []);

  return <div ref={host} role="group" aria-label={label} className="h-full w-full overflow-hidden rounded-b-md bg-[#0a0a0a] p-3" />;
}
