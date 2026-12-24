import { useQueryClient, type Query } from "@tanstack/react-query";
import { useEffect } from "react";
import { followEvents } from "./stream";

/** What a kind of event makes out of date, by the first part of the query key. */
const STALE: Record<string, string[]> = {
  deploy: ["deployments", "deployment", "service-envs", "pushes", "builds", "instances", "domains", "env", "usage", "daemons"],
  instance: ["instances", "daemons", "service-envs"],
  service: ["service-envs", "project", "instances", "daemons", "drives", "disk"],
  settings: ["settings", "service-envs", "deployments", "instances"],
  disk: ["disk", "drives"],
  org: ["plan", "me", "usage"],
};
export const staleAfter = (kind: string) => STALE[kind.split(".")[0]!] ?? [];

/**
 * Keeps every page current without a reload: the org timeline says what happened, and whatever is on screen that it makes
 * out of date is fetched again. Events that come together (a deploy makes several) are answered with one round of requests.
 */
export function useLiveData(org: string | undefined) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!org) return;
    const stale = new Set<string>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      timer = undefined;
      const keys = new Set(stale);
      stale.clear();
      void qc.invalidateQueries({
        predicate: (q: Query) => {
          const [name, of] = q.queryKey as [string, string?];
          if (typeof of === "string" && of !== org) return false;
          // A timeline that was paged back is followed by its own page; a short one (a card) is simply read again.
          if (name === "events") return ((q.state.data as { pages?: unknown[] } | undefined)?.pages?.length ?? 0) <= 1;
          return keys.has(name);
        },
      });
    };
    const stop = followEvents(org, [], (e) => {
      staleAfter(e.kind).forEach((k) => stale.add(k));
      timer ??= setTimeout(flush, 250);
    });
    return () => {
      stop();
      clearTimeout(timer);
    };
  }, [org, qc]);
}
