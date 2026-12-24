import { isNotDeployed } from "@/api/client";
import { ContainerOnly } from "@/components/app/container-only";
import { LoadErrorCard } from "@/components/app/load-error";
import { useParams, useSearch } from "@tanstack/react-router";
import { Activity, BarChart3, Download, Hammer, Pause, Play, RefreshCw, ScrollText, Search, SlidersHorizontal } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { fetchRuntimeLogs, LOG_PAGE, useRuntimeLogs } from "@/api/hooks";
import type { RuntimeLogLine } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { FilterPill } from "@/components/app/filter-pill";
import { LogHistogram } from "@/components/app/log-histogram";
import { NavLink } from "@/components/app/nav-link";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { filtersSet, hasWindow, logQuery, RANGES, type LogSearch } from "@/lib/logfilters";
import { rowLevel } from "@/lib/logs";
import { paths } from "@/lib/paths";
import { csv, useSetSearch } from "@/lib/search";
import { followLogs } from "@/lib/stream";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { LogRowSheet, type LogRowData } from "./row-sheet";
import { LogSettingsSheet } from "./settings-sheet";
import { stamp, useLogView } from "./view";

const lineKey = (l: RuntimeLogLine) => (l.id !== undefined ? `i${l.id}` : `${l.ts}|${l.data}`);
const hhmmss = (sec: string) => stamp(new Date(Number(sec) * 1000).toISOString(), false).slice(0, 8);

function Source({ href, icon, title, children }: { href: string; icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <NavLink href={href} className="flex gap-3 rounded-md p-3 text-left shadow-[0_0_0_1px_var(--ds-alpha-200)] hover:bg-hover">
      <span className="mt-0.5 text-muted [&_svg]:size-4">{icon}</span>
      <span><span className="block font-medium">{title}</span><span className="text-muted">{children}</span></span>
    </NavLink>
  );
}

/**
 * Runtime logs. The filters live in the URL and are set from the sidebar's Logs panel (level, source, instance,
 * deployment, time range) and from the histogram; new lines stream in while Live is on, and older ones load on request.
 */
export const RuntimeLogsPage = () => <ContainerOnly title="Runtime logs"><RuntimeLogsView /></ContainerOnly>;

function RuntimeLogsView() {
  const { org = "", projectId = "", se = "", deploymentId } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const search = useSearch({ strict: false }) as LogSearch;
  const set = useSetSearch();
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const [view, setView] = useLogView();
  const [query, setQuery] = useState(search.q ?? "");
  const [live, setLive] = useState(true);
  const [streamed, setStreamed] = useState<RuntimeLogLine[]>([]);
  const [older, setOlder] = useState<RuntimeLogLine[]>([]);
  const [olderState, setOlderState] = useState<"idle" | "loading" | "done">("idle");
  const [open, setOpen] = useState<LogRowData>();
  const [settings, setSettings] = useState(false);
  const searchBox = useRef<HTMLInputElement>(null);

  const filter = logQuery(search, deploymentId);
  const fkey = JSON.stringify(filter);
  const q = useRuntimeLogs(org, selected?.id, filter);
  const levels = csv(search.level);
  const streams = csv(search.stream);
  const ended = !!search.until; // a window that has ended has nothing to follow
  const following = live && !ended && !!selected;

  useEffect(() => setQuery(search.q ?? ""), [search.q]);
  // A different search starts over: what was streamed or paged in belongs to the old one.
  useEffect(() => {
    setStreamed([]);
    setOlder([]);
    setOlderState("idle");
  }, [fkey, selected?.id]);
  useEffect(() => {
    if (!following || !selected) return;
    return followLogs(org, selected.id, filter, (l) => setStreamed((cur) => [...cur, l].slice(-2000)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [following, org, selected?.id, fkey]);
  // "/" jumps to the search box, as everywhere else in the dashboard.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (e.key !== "/" || e.metaKey || e.ctrlKey || t?.closest("input, textarea, [contenteditable], [role=dialog]")) return;
      e.preventDefault();
      searchBox.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  const all = useMemo(() => {
    const by = new Map<string, RuntimeLogLine>();
    for (const l of [...older, ...(q.data ?? []), ...streamed]) by.set(lineKey(l), l);
    return [...by.values()];
  }, [older, q.data, streamed]);

  const rows = useMemo<LogRowData[]>(
    () =>
      all
        .map((l) => ({ id: l.id, ts: l.ts, ms: Date.parse(l.ts ?? ""), stream: l.stream, instance: l.instance, text: (l.data ?? "").replace(/\n$/, ""), level: rowLevel(l) }))
        .filter((r) => (levels.length === 0 || levels.includes(r.level)) && (streams.length === 0 || streams.includes(r.stream ?? "stdout")))
        .sort((a, b) => a.ms - b.ms)
        .reverse(), // newest first
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [all, search.level, search.stream],
  );

  async function loadOlder() {
    const oldest = Math.min(...all.map((l) => Date.parse(l.ts ?? "")).filter((n) => !Number.isNaN(n)));
    if (!selected || !Number.isFinite(oldest)) return;
    setOlderState("loading");
    try {
      // The API's cursor pages forward in time, so older lines are asked for by time: everything before the oldest we have.
      const got = await fetchRuntimeLogs(org, selected.id, filter, { until: Math.floor(oldest / 1000) + 1 });
      const known = new Set(all.map(lineKey));
      const fresh = got.filter((l) => !known.has(lineKey(l)));
      setOlder((cur) => [...fresh, ...cur]);
      setOlderState(fresh.length === 0 || got.length < LOG_PAGE ? "done" : "idle");
    } catch {
      toast.error("Couldn't load older logs.");
      setOlderState("idle");
    }
  }

  const download = () => {
    const blob = new Blob([rows.slice().reverse().map((r) => `${r.ts} ${r.stream} ${r.text}`).join("\n")], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `${selected?.service_name ?? "service"}-logs.txt`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  const clearAll = () => set({ q: undefined, level: undefined, stream: undefined, instance: undefined, deployment: undefined, range: undefined, since: undefined, until: undefined });
  const narrowed = !!search.q || filtersSet(search);
  const canOlder = olderState !== "done" && (older.length > 0 || (q.data?.length ?? 0) >= LOG_PAGE);
  const pathDeployment = deploymentId ?? search.deployment;
  const windowLabel = search.range ? (RANGES.find((r) => r.value === search.range)?.label ?? search.range) : `${search.since ? hhmmss(search.since) : "…"} – ${search.until ? hhmmss(search.until) : "now"}`;

  return (
    <div className="min-w-0">
      <h1 className="sr-only">Logs</h1>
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
        <Input ref={searchBox} aria-label="Search logs" placeholder="Search logs…  ( / )" left={<Search strokeWidth={1.5} />} value={query} onChange={(e) => setQuery(e.target.value)} wrapperClassName="min-w-48 flex-1" />
        <Tooltip content={ended ? "A time window that has ended can't be followed" : following ? "Stop following" : "Follow new lines"}>
          <Button type="button" variant="secondary" aria-pressed={following} disabled={ended} onClick={() => setLive(!live)}>
            {following ? <Pause strokeWidth={1.5} /> : <Play strokeWidth={1.5} />} Live
            {following && <span aria-hidden className="size-1.5 animate-pulse rounded-full bg-teal" />}
          </Button>
        </Tooltip>
        <Tooltip content="Refresh"><Button type="button" variant="secondary" size="icon" aria-label="Refresh" onClick={() => void q.refetch()}><RefreshCw strokeWidth={1.5} className={cn(q.isFetching && "animate-spin")} /></Button></Tooltip>
        <Tooltip content="Download"><Button type="button" variant="secondary" size="icon" aria-label="Download logs" onClick={download} disabled={rows.length === 0}><Download strokeWidth={1.5} /></Button></Tooltip>
        <Tooltip content="Log settings"><Button type="button" variant="secondary" size="icon" aria-label="Log settings" onClick={() => setSettings(true)}><SlidersHorizontal strokeWidth={1.5} /></Button></Tooltip>
      </form>

      {(filtersSet(search) || search.q) && (
        <div className="flex flex-wrap items-center gap-2 px-4 pb-1">
          {search.q && <FilterPill label="Search" value={search.q} onClear={() => set({ q: undefined })} />}
          {levels.length > 0 && <FilterPill label="Level" value={levels.join(", ")} onClear={() => set({ level: undefined })} />}
          {streams.length > 0 && <FilterPill label="Source" value={streams.join(", ")} onClear={() => set({ stream: undefined })} />}
          {search.instance && <FilterPill label="Instance" value={`#${search.instance}`} onClear={() => set({ instance: undefined })} />}
          {search.deployment && !deploymentId && <FilterPill label="Deployment" value={search.deployment} onClear={() => set({ deployment: undefined })} />}
          {hasWindow(search) && <FilterPill label="Time" value={windowLabel} onClear={() => set({ range: undefined, since: undefined, until: undefined })} />}
        </div>
      )}

      <LogHistogram
        times={rows.map((r) => r.ms)}
        errors={rows.map((r) => r.level === "error")}
        onSelect={(from, to) => set({ since: String(Math.floor(from / 1000)), until: String(Math.ceil(to / 1000)), range: undefined })}
      />

      <div role="table" aria-label="Runtime logs" className="text-sm">
        <div role="row" className="grid grid-cols-[110px_80px_1fr] gap-4 border-b border-line px-4 py-2 text-muted">
          <span role="columnheader">Time</span><span role="columnheader">Source</span><span role="columnheader">Message</span>
        </div>
        {isNotDeployed(q.error) ? (
          <EmptyState icon={<ScrollText strokeWidth={1.5} />} title="Nothing is deployed yet">Runtime logs appear here once this service has been deployed.</EmptyState>
        ) : q.isLoadingError ? <LoadErrorCard query={q} what="logs" /> : q.isLoading || !selected ? (
          [0, 1, 2, 3, 4, 5].map((i) => <div key={i} className="px-4 py-2"><Skeleton className="h-4 w-full" /></div>)
        ) : rows.length === 0 ? (
          narrowed ? (
            <EmptyState icon={<ScrollText />} title="No logs match your filters" action={<Button onClick={clearAll}>Reset filters</Button>}>
              Try a different search or time range, or reset the filters.
            </EmptyState>
          ) : (
            <div>
              <EmptyState icon={<ScrollText />} title="No runtime logs yet">Runtime logs show what the service's containers write to stdout and stderr.</EmptyState>
              <div className="mx-auto mb-10 max-w-3xl px-4">
                <div className="mb-3 font-medium">Other data sources</div>
                <div className="grid gap-3 sm:grid-cols-3">
                  <Source href={selected.current_deployment_id ? paths.deployment(org, projectId, se, selected.current_deployment_id) : paths.deployments(org, projectId, se)} icon={<Hammer strokeWidth={1.5} />} title="Build logs">What the build wrote.</Source>
                  <Source href={paths.projectActivity(org, projectId)} icon={<Activity strokeWidth={1.5} />} title="Activity">Deployments and changes.</Source>
                  <Source href={paths.metrics(org, projectId, se)} icon={<BarChart3 strokeWidth={1.5} />} title="Metrics">CPU, memory and traffic.</Source>
                </div>
              </div>
            </div>
          )
        ) : (
          <>
            {rows.map((r, i) => (
              <div
                role="row"
                tabIndex={0}
                key={`${r.id ?? r.ts}-${i}`}
                onClick={() => setOpen(r)}
                onKeyDown={(e) => e.key === "Enter" && setOpen(r)}
                className={cn("grid cursor-pointer grid-cols-[110px_80px_1fr] gap-4 border-b border-line/50 px-4 font-mono outline-offset-[-2px] hover:bg-hover/50", view.dense ? "py-0.5" : "py-1.5", r.level === "error" && "bg-red/10", r.level === "warn" && "bg-amber/10")}
              >
                <time role="cell" className="num text-[var(--ds-log-time)]">{stamp(r.ts, view.utc)}</time>
                <span role="cell" className="inline-flex items-center gap-1.5 font-sans text-muted"><span aria-hidden className={cn("size-1.5 rounded-full", r.stream === "stderr" ? "bg-red" : "bg-[var(--ds-gray-600)]")} />{r.stream}</span>
                <span role="cell" className={cn("min-w-0", view.wrap ? "whitespace-pre-wrap break-words" : "truncate", r.level === "error" && "text-red", r.level === "warn" && "text-amber")}>{r.text}</span>
              </div>
            ))}
            {canOlder && (
              <div className="flex justify-center p-4">
                <Button variant="secondary" disabled={olderState === "loading"} onClick={() => void loadOlder()}>{olderState === "loading" ? "Loading…" : "Load older"}</Button>
              </div>
            )}
          </>
        )}
      </div>

      {open && <LogRowSheet row={open} deployment={pathDeployment ? { id: pathDeployment, href: paths.deployment(org, projectId, se, pathDeployment) } : undefined} onClose={() => setOpen(undefined)} />}
      {settings && <LogSettingsSheet view={view} onChange={setView} onClose={() => setSettings(false)} />}
    </div>
  );
}
