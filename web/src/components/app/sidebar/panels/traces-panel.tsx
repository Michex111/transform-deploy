import { ChevronDown } from "lucide-react";
import { useState, type ReactNode } from "react";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Segmented } from "@/components/ui/segmented";
import { cn } from "@/lib/cn";
import { TIME_RANGES, rangeAllowed } from "@/lib/timerange";
import { SPAN_KINDS, filtersActive, type FilterKey } from "@/lib/traces";
import { useTraceView } from "@/features/traces/view";
import { PanelHeader } from "../panel";

function Group({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  return (
    <div className="mb-3">
      <button aria-expanded={open} onClick={() => setOpen(!open)} className="mb-2 flex h-8 w-full items-center gap-1.5 text-left font-medium tracking-[var(--tracking-ui)]">
        <ChevronDown className={cn("size-4 text-muted transition-transform", !open && "-rotate-90")} strokeWidth={1.5} />
        {title}
      </button>
      {open && children}
    </div>
  );
}

const STATUS_DOT: Record<string, string> = { error: "var(--ds-red-700)", ok: "var(--ds-teal-700)" };
const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];

/**
 * The Traces panel: a Spans | Traces switch, then filter groups whose options and counts come from what the page is showing.
 * Every pick is a URL parameter (the page reads the same ones).
 */
export function TracesPanel({ onBack }: { onBack: () => void }) {
  const v = useTraceView();
  const gates = rangeGates(usePlatformLimits(v.org).data?.limits);
  const facets = v.query.data?.facets;
  const group = (k: FilterKey, title: string, items?: { value: string; label?: string }[]) => {
    type Opt = { value: string; label?: string };
    const f = facets?.[k] ?? {};
    const list = ((items ?? Object.keys(f).sort((a, b) => f[b]! - f[a]!).slice(0, 10).map((value) => ({ value }))) as Opt[]).map((i) => ({ value: i.value, label: i.label ?? i.value, count: f[i.value] ?? 0, dot: k === "status" ? STATUS_DOT[i.value] : undefined }));
    // A pick that the window no longer has still shows, so it can be cleared.
    for (const s of v.filters[k]) if (!list.some((i) => i.value === s)) list.push({ value: s, label: s, count: 0, dot: undefined });
    return (
      <Group title={title}>
        {list.length ? <CheckboxList label={title} selected={v.filters[k]} onToggle={(x) => v.toggle(k, x)} items={list} /> : <p className="px-2.5 text-muted">No options.</p>}
      </Group>
    );
  };
  const ranges = TIME_RANGES.filter((r) => rangeAllowed(r, gates)).map((r) => ({ value: r.value, label: r.label }));
  const custom = v.range.value === "custom";
  return (
    <div>
      <PanelHeader title="Traces" onBack={onBack} />
      <Segmented label="List" fill value={v.list} onChange={(x) => v.set({ list: x === "spans" ? undefined : x })} options={[{ value: "spans", label: "Spans" }, { value: "traces", label: "Traces" }]} className="mb-4" />
      <div className="mb-3 flex h-8 items-center justify-between">
        <span className="font-medium tracking-[var(--tracking-ui)]">Filters</span>
        {(filtersActive(v.filters) || v.range.value !== "1h") && <Button size="sm" variant="secondary" onClick={v.reset}>Reset</Button>}
      </div>
      <Group title="Timeline">
        <CheckboxList label="Timeline" selected={[v.range.value]} onToggle={(x) => v.range.onChange(x)} items={[...ranges, ...(custom ? [{ value: "custom", label: "Custom range" }] : [])]} />
      </Group>
      {v.list === "spans" ? (
        <>
          {group("status", "Status", [{ value: "error", label: "Error" }, { value: "ok", label: "Ok" }])}
          {group("kind", "Kind", SPAN_KINDS.map((k) => ({ value: k, label: k[0]!.toUpperCase() + k.slice(1) })))}
          {group("service", "Service")}
          {group("span", "Span")}
        </>
      ) : (
        <>
          {group("status", "Status", [{ value: "error", label: "Error" }, { value: "ok", label: "Ok" }])}
          {group("method", "Method", METHODS.map((m) => ({ value: m })))}
          {group("route", "Route")}
          {group("path", "Path")}
        </>
      )}
    </div>
  );
}
