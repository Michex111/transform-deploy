import { format } from "date-fns";
import { useMemo } from "react";

/** A thin strip of bars over the log table: lines per time bucket, errors in red. Mono labels at four ticks. */
export function LogHistogram({ times, errors, buckets = 80 }: { times: number[]; errors: boolean[]; buckets?: number }) {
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

  return (
    <div aria-hidden className="px-4 pb-1 pt-3">
      <div className="flex h-10 items-end gap-px border-b border-line">
        {bins.map((b, i) => (
          <div key={i} className="flex flex-1 flex-col justify-end" style={{ height: "100%" }}>
            {b.e > 0 && <div className="bg-red" style={{ height: `${(b.e / max) * 100}%` }} />}
            {b.n - b.e > 0 && <div className="bg-[var(--ds-gray-600)]" style={{ height: `${((b.n - b.e) / max) * 100}%` }} />}
          </div>
        ))}
      </div>
      <div className="mt-1 flex justify-between font-mono text-xs text-faint">
        {[0, 1, 2, 3].map((i) => (
          <span key={i}>{times.length ? format(new Date(from + ((to - from) * i) / 3), "HH:mm:ss") : ""}</span>
        ))}
      </div>
    </div>
  );
}
