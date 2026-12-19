import { useParams, useSearch } from "@tanstack/react-router";
import { ChevronDown } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useRuntimeLogs } from "@/api/hooks";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { rowLevel } from "@/lib/logs";
import { csv, toCsv, useSetSearch } from "@/lib/search";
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

const LEVELS = [
  { value: "info", label: "Info", dot: "var(--ds-gray-600)" },
  { value: "warn", label: "Warning", dot: "var(--ds-amber-700)" },
  { value: "error", label: "Error", dot: "var(--ds-red-700)" },
];
const STREAMS = [
  { value: "stdout", label: "stdout", dot: "var(--ds-gray-600)" },
  { value: "stderr", label: "stderr", dot: "var(--ds-red-700)" },
  { value: "system", label: "system", dot: "var(--ds-blue-700)" },
];

/** The Logs panel: filters that live in the URL (`level`, `stream`), so the page and this panel share them. */
export function LogsPanel({ onBack }: { onBack: () => void }) {
  const { org = "", se } = useParams({ strict: false }) as { org?: string; se?: string };
  const search = useSearch({ strict: false }) as { q?: string; level?: string; stream?: string };
  const set = useSetSearch();
  const lines = useRuntimeLogs(org, se, { q: search.q ?? "", live: false }).data ?? [];
  const level = csv(search.level);
  const stream = csv(search.stream);

  const toggle = (key: "level" | "stream", cur: string[], v: string) => set({ [key]: toCsv(cur.includes(v) ? cur.filter((x) => x !== v) : [...cur, v]) });
  const count = (f: (l: (typeof lines)[number]) => boolean) => lines.filter(f).length;

  return (
    <div>
      <PanelHeader title="Logs" onBack={onBack} />
      <div className="mb-3 flex h-8 items-center justify-between">
        <span className="font-medium tracking-[var(--tracking-ui)]">Filters</span>
        {(level.length > 0 || stream.length > 0) && (
          <Button size="sm" variant="secondary" onClick={() => set({ level: undefined, stream: undefined })}>Reset</Button>
        )}
      </div>
      <Group title="Level">
        <CheckboxList label="Level" selected={level} onToggle={(v) => toggle("level", level, v)} items={LEVELS.map((l) => ({ ...l, count: count((x) => rowLevel(x) === l.value) }))} />
      </Group>
      <Group title="Source">
        <CheckboxList label="Source" selected={stream} onToggle={(v) => toggle("stream", stream, v)} items={STREAMS.map((s) => ({ ...s, count: count((x) => (x.stream ?? "stdout") === s.value) }))} />
      </Group>
    </div>
  );
}
