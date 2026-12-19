import { useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { ChevronRight, Download, Pause, Play, RefreshCw, ScrollText, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useRuntimeLogs } from "@/api/hooks";
import { EmptyState } from "@/components/app/empty-state";
import { LogHistogram } from "@/components/app/log-histogram";
import { levelOf } from "@/components/app/log-viewer";
import { ServiceEnvSelect } from "@/components/app/service-env-select";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/cn";
import { logTime } from "@/lib/format";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const ROUTE = "/authed/$org/p/$projectId/logs" as const;
const STREAMS = ["stdout", "stderr", "system"] as const;

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  const [open, setOpen] = useState(true);
  return (
    <div className="border-b border-line py-2">
      <button onClick={() => setOpen(!open)} aria-expanded={open} className="flex h-8 w-full items-center gap-2 text-left text-muted hover:text-fg">
        <ChevronRight className={cn("size-4 transition-transform", open && "rotate-90")} strokeWidth={1.5} />
        {title}
      </button>
      {open && <div className="space-y-1 pb-1 pl-6">{children}</div>}
    </div>
  );
}

export function RuntimeLogsPage() {
  const { org, projectId } = useParams({ from: ROUTE });
  const { env } = useSearch({ from: ROUTE });
  const navigate = useNavigate();
  const { all, selected } = useSelectedServiceEnv(org, projectId, env);
  const [query, setQuery] = useState("");
  const [submitted, setSubmitted] = useState("");
  const [live, setLive] = useState(true);
  const [streams, setStreams] = useState<Set<string>>(new Set(STREAMS));
  const q = useRuntimeLogs(org, selected?.id, { q: submitted, live });

  const rows = useMemo(
    () =>
      [...(q.data ?? [])]
        .filter((l) => streams.has(l.stream ?? "stdout"))
        .reverse() // newest first
        .map((l) => ({ ...l, ms: Date.parse(l.ts ?? ""), text: (l.data ?? "").replace(/\n$/, ""), bad: l.stream === "stderr" || levelOf(l.data ?? "") === "error" })),
    [q.data, streams],
  );

  const download = () => {
    const blob = new Blob([rows.slice().reverse().map((r) => `${r.ts} ${r.stream} ${r.text}`).join("\n")], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `${selected?.service_name ?? "service"}-logs.txt`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  return (
    <div className="flex min-h-full">
      <aside aria-label="Filters" className="hidden w-60 shrink-0 border-r border-line p-4 lg:block">
        <div className="mb-3 font-medium tracking-[var(--tracking-ui)]">Filters</div>
        <Group title="Source">
          {STREAMS.map((s) => (
            <label key={s} className="flex h-7 cursor-pointer items-center gap-2">
              <input
                type="checkbox"
                className="size-4 accent-[var(--ds-blue-700)]"
                checked={streams.has(s)}
                onChange={() => setStreams((cur) => { const n = new Set(cur); if (n.has(s)) n.delete(s); else n.add(s); return n; })}
              />
              {s}
            </label>
          ))}
        </Group>
        <Group title="Instance">
          <span className="text-muted">Instance 0</span>
        </Group>
      </aside>

      <div className="min-w-0 flex-1">
        <form
          className="flex flex-wrap items-center gap-2 p-4"
          onSubmit={(e) => {
            e.preventDefault();
            setSubmitted(query);
          }}
        >
          <ServiceEnvSelect envs={all} value={selected?.id} onChange={(id) => void navigate({ to: ".", search: { env: id } })} />
          <Input aria-label="Search logs" placeholder="Search logs…" left={<Search strokeWidth={1.5} />} value={query} onChange={(e) => setQuery(e.target.value)} wrapperClassName="min-w-48 flex-1" />
          <Button type="button" variant="secondary" aria-pressed={live} onClick={() => setLive(!live)}>
            {live ? <Pause strokeWidth={1.5} /> : <Play strokeWidth={1.5} />} Live
            {live && <span aria-hidden className="size-1.5 animate-pulse rounded-full bg-teal" />}
          </Button>
          <Button type="button" variant="secondary" size="icon" aria-label="Refresh" onClick={() => void q.refetch()}><RefreshCw strokeWidth={1.5} className={cn(q.isFetching && "animate-spin")} /></Button>
          <Button type="button" variant="secondary" size="icon" aria-label="Download logs" onClick={download} disabled={rows.length === 0}><Download strokeWidth={1.5} /></Button>
        </form>

        <LogHistogram times={rows.map((r) => r.ms)} errors={rows.map((r) => r.bad)} />

        <div role="table" aria-label="Runtime logs" className="text-sm">
          <div role="row" className="grid grid-cols-[110px_80px_1fr] gap-4 border-b border-line px-4 py-2 text-muted">
            <span role="columnheader">Time</span><span role="columnheader">Source</span><span role="columnheader">Message</span>
          </div>
          {q.isLoading || !selected ? (
            [0, 1, 2, 3, 4, 5].map((i) => <div key={i} className="px-4 py-2"><Skeleton className="h-4 w-full" /></div>)
          ) : rows.length === 0 ? (
            <EmptyState icon={<ScrollText />} title={submitted ? "No logs match your search" : "No runtime logs yet"}>
              {submitted ? "Try a different search or clear the filters." : "Runtime logs show what the service's containers write to stdout and stderr."}
            </EmptyState>
          ) : (
            rows.map((r, i) => (
              <div role="row" key={`${r.id ?? r.ts}-${i}`} className={cn("grid grid-cols-[110px_80px_1fr] gap-4 border-b border-line/50 px-4 py-1.5 font-mono hover:bg-hover/50", r.bad && "bg-red/10")}>
                <time role="cell" className="num text-[var(--ds-log-time)]">{Number.isNaN(r.ms) ? "" : logTime(r.ts!)}</time>
                <span role="cell" className="inline-flex items-center gap-1.5 font-sans text-muted"><span aria-hidden className={cn("size-1.5 rounded-full", r.stream === "stderr" ? "bg-red" : "bg-[var(--ds-gray-600)]")} />{r.stream}</span>
                <span role="cell" className={cn("whitespace-pre-wrap break-words", r.bad && "text-red")}>{r.text}</span>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
