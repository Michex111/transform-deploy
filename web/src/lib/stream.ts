import { MOCK, mockLiveBuild, mockFollowEvents } from "@/api/mock";
import type { ApiEvent, BuildLogLine } from "@/api/types";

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
