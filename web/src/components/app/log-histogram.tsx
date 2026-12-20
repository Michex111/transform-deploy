import { format } from "date-fns";
import { useEffect, useMemo, useState } from "react";
import { cn } from "@/lib/cn";

/**
 * A thin strip of bars over the log table: lines per time bucket, errors in red, mono labels at four ticks.
 * Press on a bar and drag across others (or just click one) to pick a time range; `onSelect` gets its bounds in ms.
 * Hovering a bar says how many lines it holds.
 */
export function LogHistogram({ times, errors, buckets = 80, onSelect }: { times: number[]; errors: boolean[]; buckets?: number; onSelect?: (fromMs: number, toMs: number) => void }) {
  const { bins, from, to, max } = useMemo(() => {
    if (times.length === 0) return { bins: [] as { n: number; e: number }[], from: 0, to: 0, max: 1 };
    const from = Math.min(...times);
    const to = Math.max(...times) + 1;
    const bins = Array.from({ length: buckets }, () => ({ n: 0, e: 0 }));
    times.forEach((t, i) => {
      const b = bins[Math.min(buckets - 1, Math.floor(((t - from) / (to - from)) * buckets))]!;
      b.n++;
      if (errors[i]) b.e++;
    });
    return { bins, from, to, max: Math.max(1, ...bins.map((b) => b.n)) };
  }, [times, errors, buckets]);

  const [anchor, setAnchor] = useState<number | null>(null);
  const [over, setOver] = useState<number | null>(null);
  const span = (to - from) / buckets;
  const startOf = (i: number) => from + span * i;
  const lo = anchor === null || over === null ? null : Math.min(anchor, over);
  const hi = anchor === null || over === null ? null : Math.max(anchor, over);

  const commit = () => {
    if (anchor !== null && onSelect) {
      const a = Math.min(anchor, over ?? anchor);
      const b = Math.max(anchor, over ?? anchor);
      onSelect(Math.floor(startOf(a)), Math.ceil(startOf(b + 1)));
    }
    setAnchor(null);
  };
  // Letting go outside the strip still ends the drag.
  useEffect(() => {
    if (anchor === null) return;
    const up = () => commit();
    window.addEventListener("pointerup", up);
    return () => window.removeEventListener("pointerup", up);
  });

  const label = (i: number) => `${bins[i]!.n} ${bins[i]!.n === 1 ? "line" : "lines"} · ${format(new Date(startOf(i)), "HH:mm:ss")}`;

  return (
    <div className="px-4 pb-1 pt-3">
      <div role="group" aria-label="Log volume" className="flex h-10 touch-none select-none items-end gap-px border-b border-line" onPointerLeave={() => anchor === null && setOver(null)}>
        {bins.map((b, i) => (
          <div
            key={i}
            title={label(i)}
            data-bin={i}
            onPointerDown={() => { setAnchor(i); setOver(i); }}
            onPointerOver={() => setOver(i)}
            onPointerUp={commit}
            className={cn("flex h-full flex-1 flex-col justify-end", onSelect && "cursor-crosshair", lo !== null && hi !== null && i >= lo && i <= hi ? "bg-blue/20" : over === i && "bg-hover")}
          >
            {b.e > 0 && <div className="bg-red" style={{ height: `${(b.e / max) * 100}%` }} />}
            {b.n - b.e > 0 && <div className="bg-[var(--ds-gray-600)]" style={{ height: `${((b.n - b.e) / max) * 100}%` }} />}
          </div>
        ))}
      </div>
      <div aria-hidden className="mt-1 flex justify-between font-mono text-xs text-faint">
        {[0, 1, 2, 3].map((i) => (
          <span key={i}>{times.length ? format(new Date(from + ((to - from) * i) / 3), "HH:mm:ss") : ""}</span>
        ))}
      </div>
      <div aria-live="polite" className="h-4 text-center font-mono text-xs text-muted">{over !== null && bins[over] ? label(over) : onSelect && bins.length ? "Drag across the bars to pick a time range" : ""}</div>
    </div>
  );
}
