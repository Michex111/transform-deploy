import { useCallback, useEffect, useMemo, useState } from "react";
import { useEvents } from "@/api/org";
import type { ApiEvent } from "@/api/types";
import { followEvents } from "@/lib/stream";

/** What is worth a person's attention: things that broke or are about to. (The timeline has the rest.) */
export const NOTIFY_KINDS = ["alert.fired", "deploy.failed", "instance.crashed", "instance.oom", "instance.unhealthy", "disk.nearly_full", "disk.full", "disk.host_unavailable", "org.suspended"];

interface Marks {
  read: number[];
  archived: number[];
}
const KEEP = 500;
const key = (org: string) => `notifications:${org}`;
function load(org: string): Marks {
  try {
    const v = JSON.parse(localStorage.getItem(key(org)) ?? "null") as Marks | null;
    return { read: v?.read ?? [], archived: v?.archived ?? [] };
  } catch {
    return { read: [], archived: [] };
  }
}

/**
 * The bell's inbox: events that need attention, kept current over the events stream. Read and archived marks live in
 * this browser (the control plane has no per-person inbox yet; see API_REQUESTS.md).
 */
export function useNotifications(org: string) {
  const q = useEvents(org, NOTIFY_KINDS);
  const [live, setLive] = useState<ApiEvent[]>([]);
  const [marks, setMarks] = useState<Marks>(() => load(org));

  useEffect(() => setMarks(load(org)), [org]);
  useEffect(() => {
    if (!org) return;
    setLive([]);
    return followEvents(org, NOTIFY_KINDS, (e) => setLive((l) => (l.some((x) => x.id === e.id) ? l : [e, ...l])));
  }, [org]);

  const items = useMemo(() => {
    const loaded = (q.data?.pages ?? []).flatMap((p) => p.items);
    const seen = new Set(loaded.map((e) => e.id));
    return [...live.filter((e) => !seen.has(e.id)), ...loaded].sort((a, b) => b.id - a.id).slice(0, 50);
  }, [q.data, live]);

  const update = useCallback((f: (m: Marks) => Marks) => {
    setMarks((m) => {
      const next = f(m);
      const trimmed = { read: next.read.slice(-KEEP), archived: next.archived.slice(-KEEP) };
      localStorage.setItem(key(org), JSON.stringify(trimmed));
      return trimmed;
    });
  }, [org]);

  const read = new Set(marks.read);
  const archived = new Set(marks.archived);
  const inbox = items.filter((e) => !archived.has(e.id));
  return {
    loading: q.isLoading,
    inbox,
    archive: items.filter((e) => archived.has(e.id)),
    isRead: (id: number) => read.has(id),
    unread: inbox.filter((e) => !read.has(e.id)).length,
    markRead: (id: number) => update((m) => (m.read.includes(id) ? m : { ...m, read: [...m.read, id] })),
    markAllRead: () => update((m) => ({ ...m, read: [...new Set([...m.read, ...inbox.map((e) => e.id)])] })),
    archiveOne: (id: number) => update((m) => ({ read: m.read.includes(id) ? m.read : [...m.read, id], archived: [...new Set([...m.archived, id])] })),
    unarchiveOne: (id: number) => update((m) => ({ ...m, archived: m.archived.filter((x) => x !== id) })),
  };
}
