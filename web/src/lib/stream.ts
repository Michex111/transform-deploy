import { MOCK, mockFollowEvents, mockFollowLogs, mockLiveBuild } from "@/api/mock";
import type { ApiEvent, BuildLogLine, RuntimeLogLine } from "@/api/types";
import type { LogQuery } from "@/lib/logfilters";

/**
 * Follow a running build's log as server-sent events: `log` carries a line, `end` closes the stream.
 * The browser reconnects by itself with Last-Event-ID, so a dropped connection does not repeat lines
 * (callers de-duplicate on `seq` anyway). Returns a function that stops following.
 */
export function followBuildLog(org: string, buildId: string, onLine: (l: BuildLogLine) => void, onEnd: () => void): () => void {
  if (MOCK) return mockLiveBuild(buildId, onLine, onEnd);
  const es = new EventSource(`/api/v1/orgs/${encodeURIComponent(org)}/builds/${encodeURIComponent(buildId)}/logs`);
  es.addEventListener("log", (e) => onLine(JSON.parse((e as MessageEvent<string>).data) as BuildLogLine));
  es.addEventListener("end", () => {
    es.close();
    onEnd();
  });
  return () => es.close();
}

/** Parse NDJSON, skipping blank or half-written lines. */
export function parseNdjson<T>(text: string): T[] {
  const out: T[] = [];
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    try {
      out.push(JSON.parse(line) as T);
    } catch {
      /* a partial line at the end of a live read */
    }
  }
  return out;
}

/**
 * Follow the org timeline live (server-sent events; each `event` carries one event, its id is the event id, so a
 * reconnect resumes without gaps). Without `after` only new events arrive. Returns a function that stops following.
 */
export function followEvents(org: string, kinds: string[], onEvent: (e: ApiEvent) => void, project?: string): () => void {
  if (MOCK) return mockFollowEvents(kinds, onEvent, project);
  const u = new URLSearchParams();
  if (project) u.append("project", project);
  for (const k of kinds) u.append("kind", k);
  const es = new EventSource(`/api/v1/orgs/${encodeURIComponent(org)}/events${u.size ? `?${u}` : ""}`);
  es.addEventListener("event", (e) => onEvent(JSON.parse((e as MessageEvent<string>).data) as ApiEvent));
  es.addEventListener("end", () => es.close());
  return () => es.close();
}

/**
 * Follow a service's runtime logs: the response stays open and the host's new lines arrive as NDJSON. Only lines
 * written from now on are asked for (`since`), and if the connection drops it is reopened from the last line seen.
 * Returns a function that stops following.
 */
export function followLogs(org: string, serviceEnvId: string, f: Pick<LogQuery, "q" | "instance" | "deploymentId">, onLine: (l: RuntimeLogLine) => void): () => void {
  if (MOCK) {
    const u = new URLSearchParams();
    if (f.q) u.set("q", f.q);
    if (f.instance != null) u.set("instance", String(f.instance));
    return mockFollowLogs(serviceEnvId, u, onLine);
  }
  const ctl = new AbortController();
  let since = Math.floor(Date.now() / 1000);
  void (async () => {
    while (!ctl.signal.aborted) {
      try {
        const u = new URLSearchParams({ follow: "true", since: String(since) });
        if (f.q) u.set("q", f.q);
        if (f.instance != null) u.set("instance", String(f.instance));
        if (f.deploymentId) u.set("deployment_id", f.deploymentId);
        const res = await fetch(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${serviceEnvId}/logs?${u}`, { signal: ctl.signal, credentials: "same-origin" });
        if (!res.ok || !res.body) throw new Error(String(res.status));
        const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
        let buf = "";
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          buf += value;
          const cut = buf.lastIndexOf("\n");
          if (cut < 0) continue;
          for (const l of parseNdjson<RuntimeLogLine>(buf.slice(0, cut))) {
            if (l.data === undefined) continue;
            onLine(l);
            if (l.ts) since = Math.max(since, Math.floor(Date.parse(l.ts) / 1000));
          }
          buf = buf.slice(cut + 1);
        }
      } catch {
        if (ctl.signal.aborted) return;
      }
      await new Promise((r) => setTimeout(r, 2000)); // the stream ended or failed: reopen after a pause
    }
  })();
  return () => ctl.abort();
}
