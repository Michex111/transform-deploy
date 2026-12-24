import { cn } from "@/lib/cn";

/** A usage bar: `used` of `cap` (-1 is "no cap"). Amber from 80%, red at the cap. */
export function Meter({ label, name = label, used, cap, format = (n) => String(n), hint }: { label: string; /** What a screen reader calls it, where the label is left to the table around it. */ name?: string; used: number; cap: number; format?: (n: number) => string; hint?: string }) {
  const unlimited = cap < 0;
  const pct = unlimited || cap === 0 ? 0 : Math.min(100, (used / cap) * 100);
  const tone = !unlimited && cap > 0 && used >= cap ? "bg-red" : pct >= 80 ? "bg-amber" : "bg-blue";
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3">
        <span className="text-muted">{label}</span>
        <span className="num font-medium">
          {format(used)}
          <span className="font-normal text-muted"> / {unlimited ? "Unlimited" : format(cap)}</span>
        </span>
      </div>
      <div role="meter" aria-label={name} aria-valuemin={0} aria-valuemax={unlimited ? undefined : cap} aria-valuenow={used} className="mt-2 h-1.5 overflow-hidden rounded-full bg-active">
        <div className={cn("h-full rounded-full transition-[width]", tone)} style={{ width: `${unlimited ? 0 : Math.max(pct, used > 0 ? 2 : 0)}%` }} />
      </div>
      {hint && <div className="mt-1 text-xs text-faint">{hint}</div>}
    </div>
  );
}
