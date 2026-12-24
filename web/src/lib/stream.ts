import { MOCK } from "@/api/mock-flag";
import type { ShellEvents, ShellHandle } from "@/api/mock/shell";
import type { ApiEvent, BuildLogLine, RuntimeLogLine, ShellTicket } from "@/api/types";
import type { LogQuery } from "@/lib/logfilters";

/** Start a mock stream once the mock has loaded, unless it was stopped before that. */
function fromMock(start: (m: typeof import("@/api/mock")) => () => void): () => void {
  let stop: (() => void) | undefined;
  let stopped = false;
  void import("@/api/mock").then((m) => {
    if (!stopped) stop = start(m);
  });
  return () => {
    stopped = true;
    stop?.();
  };
}

/**
 * Follow a running build's log as server-sent events: `log` carries a line, `end` closes the stream.
 * The browser reconnects by itself with Last-Event-ID, so a dropped connection does not repeat lines
 * (callers de-duplicate on `seq` anyway). Returns a function that stops following.
 */
export function followBuildLog(org: string, buildId: string, onLine: (l: BuildLogLine) => void, onEnd: () => void): () => void {
  if (MOCK) return fromMock((m) => m.mockLiveBuild(buildId, onLine, onEnd));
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
 * The org timeline as server-sent events; each `event` carries one event and its id is the event id, so a reconnect
 * resumes without gaps. Only new events arrive. The server ends a stream after a couple of hours and says where it got
 * to (`end`): it is opened again from there, so a dashboard left open all day stays live.
 */
function openTimeline(org: string, onEvent: (e: ApiEvent) => void): () => void {
  if (MOCK) return fromMock((m) => m.mockFollowEvents([], onEvent));
  let es: EventSource;
  const open = (after?: number) => {
    es = new EventSource(`/api/v1/orgs/${encodeURIComponent(org)}/events${after ? `?after=${after}` : ""}`);
    es.addEventListener("event", (e) => onEvent(JSON.parse((e as MessageEvent<string>).data) as ApiEvent));
    es.addEventListener("end", (e) => {
      es.close();
      open((JSON.parse((e as MessageEvent<string>).data || "{}") as { after?: number }).after);
    });
  };
  open();
  return () => es.close();
}

interface Follower {
  kinds: string[];
  project?: string;
  onEvent: (e: ApiEvent) => void;
}
const timelines = new Map<string, { followers: Set<Follower>; stop: () => void }>();

/**
 * Follow the org timeline live. Everyone who follows an org shares one stream (a browser allows only a few connections to
 * a site), and each hears the `kinds` (none means all) and the project it asked for. Returns a function that stops following.
 */
export function followEvents(org: string, kinds: string[], onEvent: (e: ApiEvent) => void, project?: string): () => void {
  let t = timelines.get(org);
  if (!t) {
    const followers = new Set<Follower>();
    t = { followers, stop: openTimeline(org, (e) => [...followers].forEach((f) => (!f.kinds.length || f.kinds.includes(e.kind)) && (!f.project || f.project === e.project_id) && f.onEvent(e))) };
    timelines.set(org, t);
  }
  const me: Follower = { kinds, project, onEvent };
  t.followers.add(me);
  return () => {
    t.followers.delete(me);
    if (t.followers.size === 0 && timelines.get(org) === t) {
      t.stop();
      timelines.delete(org);
    }
  };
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
    return fromMock((m) => m.mockFollowLogs(serviceEnvId, u, onLine));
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

export type { ShellEvents, ShellHandle };

/**
 * Open a shell with a ticket from `createShellTicket`: a WebSocket (subprotocol `transform.shell.v1`) whose first message
 * starts the shell. Binary frames in carry output (first byte: 1 standard output, 2 standard error); binary frames out are
 * standard input. The last message is `exit` or `error`, then the socket closes.
 */
export function openShell(ticket: ShellTicket, size: { cols: number; rows: number }, ev: ShellEvents): ShellHandle {
  if (MOCK) {
    let shell: ShellHandle | undefined;
    const stop = fromMock((m) => {
      shell = m.mockShell(ticket, size, ev);
      return () => shell!.close();
    });
    return { send: (data) => shell?.send(data), resize: (cols, rows) => shell?.resize(cols, rows), close: stop };
  }
  const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}${ticket.path}?ticket=${encodeURIComponent(ticket.ticket)}`, "transform.shell.v1");
  ws.binaryType = "arraybuffer";
  const enc = new TextEncoder();
  let ended = false; // an exit or error message came: the close that follows is expected
  ws.onopen = () => ws.send(JSON.stringify({ type: "start", command: [], tty: true, cols: size.cols, rows: size.rows }));
  ws.onmessage = (m) => {
    if (typeof m.data === "string") {
      let msg: { type?: string; code?: number | string; message?: string };
      try {
        msg = JSON.parse(m.data);
      } catch {
        return;
      }
      if (msg.type === "started") ev.onStarted();
      else if (msg.type === "exit") {
        ended = true;
        ev.onExit(Number(msg.code ?? 0));
      } else if (msg.type === "error") {
        ended = true;
        ev.onError(String(msg.code ?? "error"), msg.message ?? "The shell stopped.");
      }
      return;
    }
    const b = new Uint8Array(m.data as ArrayBuffer);
    if (b.length > 1) ev.onOutput(b.subarray(1));
  };
  ws.onclose = () => {
    if (!ended) ev.onError("closed", "The connection was closed.");
    ev.onClose();
  };
  return {
    send: (data) => ws.readyState === WebSocket.OPEN && ws.send(enc.encode(data)),
    resize: (cols, rows) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify({ type: "resize", cols, rows })),
    close: () => ws.close(),
  };
}
