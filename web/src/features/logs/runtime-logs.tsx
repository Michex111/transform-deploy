import { useParams, useSearch } from "@tanstack/react-router";
import { Download, Pause, Play, RefreshCw, ScrollText, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useRuntimeLogs } from "@/api/hooks";
import { NavLink } from "@/components/app/nav-link";
import { EmptyState } from "@/components/app/empty-state";
import { LogHistogram } from "@/components/app/log-histogram";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { logTime } from "@/lib/format";
import { paths } from "@/lib/paths";
import { rowLevel } from "@/lib/logs";
import { csv, useSetSearch } from "@/lib/search";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

/** Runtime logs. The filters (level, source) live in the sidebar's Logs panel and arrive here as search params. */
export function RuntimeLogsPage() {
  const { org = "", projectId = "", se = "", deploymentId } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const search = useSearch({ strict: false }) as { q?: string; level?: string; stream?: string };
  const set = useSetSearch();
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const [query, setQuery] = useState(search.q ?? "");
  const [live, setLive] = useState(true);
  const q = useRuntimeLogs(org, selected?.id, { q: search.q ?? "", live, deploymentId });
  const levels = csv(search.level);
  const streams = csv(search.stream);

  const rows = useMemo(
    () =>
      [...(q.data ?? [])]
        .map((l) => ({ ...l, ms: Date.parse(l.ts ?? ""), text: (l.data ?? "").replace(/\n$/, ""), level: rowLevel(l) }))
        .filter((r) => (levels.length === 0 || levels.includes(r.level)) && (streams.length === 0 || streams.includes(r.stream ?? "stdout")))
        .reverse(), // newest first
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [q.data, search.level, search.stream],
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
    <div className="min-w-0">
      {deploymentId && (
        <div className="flex items-center gap-2 border-b border-line px-4 py-2.5 text-muted">
          <span>Logs written while deployment <span className="font-mono text-fg">{deploymentId}</span> was the newest.</span>
          <NavLink href={paths.logs(org, projectId, se)} className="ml-auto text-fg hover:underline">All service logs</NavLink>
        </div>
      )}
      <form
        className="flex flex-wrap items-center gap-2 p-4"
        onSubmit={(e) => {
          e.preventDefault();
          set({ q: query.trim() || undefined });
        }}
      >
        <Input aria-label="Search logs" placeholder="Search logs…" left={<Search strokeWidth={1.5} />} value={query} onChange={(e) => setQuery(e.target.value)} wrapperClassName="min-w-48 flex-1" />
        <Button type="button" variant="secondary" aria-pressed={live} onClick={() => setLive(!live)}>
          {live ? <Pause strokeWidth={1.5} /> : <Play strokeWidth={1.5} />} Live
          {live && <span aria-hidden className="size-1.5 animate-pulse rounded-full bg-teal" />}
        </Button>
        <Tooltip content="Refresh"><Button type="button" variant="secondary" size="icon" aria-label="Refresh" onClick={() => void q.refetch()}><RefreshCw strokeWidth={1.5} className={cn(q.isFetching && "animate-spin")} /></Button></Tooltip>
        <Tooltip content="Download"><Button type="button" variant="secondary" size="icon" aria-label="Download logs" onClick={download} disabled={rows.length === 0}><Download strokeWidth={1.5} /></Button></Tooltip>
      </form>

      <LogHistogram times={rows.map((r) => r.ms)} errors={rows.map((r) => r.level === "error")} />

      <div role="table" aria-label="Runtime logs" className="text-sm">
        <div role="row" className="grid grid-cols-[110px_80px_1fr] gap-4 border-b border-line px-4 py-2 text-muted">
          <span role="columnheader">Time</span><span role="columnheader">Source</span><span role="columnheader">Message</span>
        </div>
        {q.isLoading || !selected ? (
          [0, 1, 2, 3, 4, 5].map((i) => <div key={i} className="px-4 py-2"><Skeleton className="h-4 w-full" /></div>)
        ) : rows.length === 0 ? (
          <EmptyState icon={<ScrollText />} title={search.q || levels.length || streams.length ? "No logs match your filters" : "No runtime logs yet"}>
            {search.q || levels.length || streams.length ? "Try a different search, or reset the filters in the sidebar." : "Runtime logs show what the service's containers write to stdout and stderr."}
          </EmptyState>
        ) : (
          rows.map((r, i) => (
            <div role="row" key={`${r.id ?? r.ts}-${i}`} className={cn("grid grid-cols-[110px_80px_1fr] gap-4 border-b border-line/50 px-4 py-1.5 font-mono hover:bg-hover/50", r.level === "error" && "bg-red/10", r.level === "warn" && "bg-amber/10")}>
              <time role="cell" className="num text-[var(--ds-log-time)]">{Number.isNaN(r.ms) ? "" : logTime(r.ts!)}</time>
              <span role="cell" className="inline-flex items-center gap-1.5 font-sans text-muted"><span aria-hidden className={cn("size-1.5 rounded-full", r.stream === "stderr" ? "bg-red" : "bg-[var(--ds-gray-600)]")} />{r.stream}</span>
              <span role="cell" className={cn("whitespace-pre-wrap break-words", r.level === "error" && "text-red", r.level === "warn" && "text-amber")}>{r.text}</span>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
