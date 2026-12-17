import { useEffect, useRef, useState } from "react";
import { query } from "../api/client";
import type { EventFilter } from "../api/hooks";
import type { TimelineEvent } from "../api/types";

export type StreamState = "connecting" | "open" | "closed";

/** The address of the live timeline. `after` is the newest event the caller already has. */
export function streamUrl(org: string, filter: EventFilter, after: number): string {
  return `/api/v1/orgs/${org}/events${query({
    project: filter.project,
    service_env: filter.serviceEnv,
    kind: filter.kinds,
    after,
  })}`;
}

/** Parses one server-sent event's data; anything that is not an event is ignored, not fatal. */
export function parseTimelineEvent(data: string): TimelineEvent | null {
  try {
    const v = JSON.parse(data) as Partial<TimelineEvent>;
    return typeof v?.id === "number" && typeof v.kind === "string" ? (v as TimelineEvent) : null;
  } catch {
    return null;
  }
}

interface Options {
  org: string;
  filter: EventFilter;
  /** The newest event id already loaded; the stream continues after it, with no gap and no repeat. */
  after: number | undefined;
  onEvent: (e: TimelineEvent) => void;
}

/**
 * Follows the organization's timeline. It opens once `after` is known (so the caller's list and
 * the stream meet exactly), and the browser reconnects by itself with Last-Event-ID.
 */
export function useEventStream({ org, filter, after, onEvent }: Options): StreamState {
  const [state, setState] = useState<StreamState>("connecting");
  const handler = useRef(onEvent);
  useEffect(() => {
    handler.current = onEvent;
  });
  const filterKey = JSON.stringify(filter);

  useEffect(() => {
    if (after === undefined) return;
    setState("connecting");
    const source = new EventSource(streamUrl(org, JSON.parse(filterKey) as EventFilter, after));
    source.onopen = () => setState("open");
    source.addEventListener("event", (m) => {
      const e = parseTimelineEvent((m as MessageEvent<string>).data);
      if (e) handler.current(e);
    });
    // A closed source (refused, signed out) will not retry; an interrupted one will.
    source.onerror = () => setState(source.readyState === EventSource.CLOSED ? "closed" : "connecting");
    return () => source.close();
    // `after` is deliberately read once per (org, filter): later events arrive on the open stream.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [org, filterKey, after === undefined]);

  return state;
}
