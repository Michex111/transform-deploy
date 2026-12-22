import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { useBuildLog } from "@/api/hooks";
import type { Build, BuildLogLine } from "@/api/types";
import { logTime } from "@/lib/format";
import { followBuildLog } from "@/lib/stream";
import { levelOf, LogViewer, type LogLine } from "./log-viewer";

/** The build's log: what exists now, plus a live tail while the build is queued or running. */
export function BuildLogPanel({ org, build }: { org: string; build: Build }) {
  const qc = useQueryClient();
  const running = build.status === "running" || build.status === "queued";
  const stored = useBuildLog(org, build.id, true);
  const [live, setLive] = useState<BuildLogLine[]>([]);

  useEffect(() => {
    if (!running) return;
    return followBuildLog(
      org,
      build.id,
      (l) => setLive((cur) => [...cur, l]),
      () => {
        void qc.invalidateQueries({ queryKey: ["build", org, build.id] });
        void qc.invalidateQueries({ queryKey: ["build-log", org, build.id] });
        void qc.invalidateQueries({ queryKey: ["deployment"] });
        void qc.invalidateQueries({ queryKey: ["deployments"] });
      },
    );
  }, [org, build.id, running, qc]);

  // Reconnects replay lines, so de-duplicate on the sequence number.
  const lines = useMemo<LogLine[]>(() => {
    const by = new Map<number, BuildLogLine>();
    for (const l of [...(stored.data ?? []), ...live]) by.set(l.seq, l);
    return [...by.values()].sort((a, b) => a.seq - b.seq).map((l) => ({ time: logTime(l.at), text: l.line, level: levelOf(l.line) }));
  }, [stored.data, live]);

  if (stored.isLoading) return <div className="p-4 text-muted">Loading log…</div>;
  return <LogViewer lines={lines} follow={running} filename={`build-${build.id}.log`} />;
}
