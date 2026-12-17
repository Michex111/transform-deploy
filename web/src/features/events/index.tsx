import { useQueryClient } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { useCallback, useMemo, useState } from "react";
import { keys, useEvents } from "../../api/hooks";
import type { EventFilter } from "../../api/hooks";
import type { TimelineEvent } from "../../api/types";
import { Empty, Loading, ProblemBanner } from "../../components/ui";
import { useEventStream } from "../../lib/eventStream";
import { timeAgo } from "../../lib/format";
import type { Feature } from "../registry";

/** One line of words for an event. Unknown kinds are shown as they are: the list grows server-side. */
export function describeEvent(e: TimelineEvent): string {
  const msg = typeof e.payload?.message === "string" ? e.payload.message : "";
  switch (e.kind) {
    case "deploy.started":
      return "Deployment started" + (msg ? `: ${msg}` : "");
    case "deploy.succeeded":
      return "Deployment succeeded";
    case "deploy.failed":
      return "Deployment failed" + (msg ? `: ${msg}` : "");
    case "deploy.canceled":
      return "Deployment canceled";
    case "deploy.skipped":
      return "Deployment skipped: " + (msg || "nothing to change");
    case "org.plan_changed":
      return `Plan changed from ${String(e.payload?.from ?? "?")} to ${String(e.payload?.to ?? "?")}`;
    default:
      return e.kind;
  }
}

/** Merges a live event into a newest-first list without duplicates. */
export function mergeEvent(list: TimelineEvent[], e: TimelineEvent): TimelineEvent[] {
  if (list.some((x) => x.id === e.id)) return list;
  return [e, ...list].sort((a, b) => b.id - a.id).slice(0, 200);
}

function EventsPage() {
  const { org, serviceEnvId } = useParams({ strict: false }) as { org: string; serviceEnvId: string };
  const filter = useMemo<EventFilter>(() => ({ serviceEnv: serviceEnvId }), [serviceEnvId]);
  const qc = useQueryClient();
  const events = useEvents(org, filter);
  const [kind, setKind] = useState("");

  // The stream continues exactly after the newest event in the list.
  const after = events.data ? (events.data[0]?.id ?? 0) : undefined;
  const onEvent = useCallback(
    (e: TimelineEvent) => qc.setQueryData<TimelineEvent[]>(keys.events(org, filter), (old) => mergeEvent(old ?? [], e)),
    [qc, org, filter],
  );
  const state = useEventStream({ org, filter, after, onEvent });

  if (events.isPending) return <Loading what="Loading events" />;
  if (events.error) return <ProblemBanner error={events.error} />;
  const shown = kind ? events.data.filter((e) => e.kind.startsWith(kind)) : events.data;
  return (
    <>
      <div className="toolbar">
        <label>
          Show{" "}
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">everything</option>
            <option value="deploy.">deploys</option>
          </select>
        </label>
        <span className="muted" role="status" data-testid="stream-state">
          {state === "open" ? "Live" : state === "connecting" ? "Connecting…" : "Not live — reload to reconnect"}
        </span>
      </div>
      {shown.length === 0 ? (
        <Empty>Nothing has happened here yet.</Empty>
      ) : (
        <ol className="timeline">
          {shown.map((e) => (
            <li key={e.id}>
              <span>{describeEvent(e)}</span>
              <time dateTime={e.created_at} className="muted">
                {timeAgo(e.created_at)}
              </time>
            </li>
          ))}
        </ol>
      )}
    </>
  );
}

export const feature: Feature = {
  id: "events",
  section: "monitor",
  label: "Events",
  path: "events",
  component: EventsPage,
};
