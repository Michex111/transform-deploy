import { useParams, useSearch } from "@tanstack/react-router";
import { History } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import { useEvents } from "@/api/org";
import type { ApiEvent } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/cn";
import { describeEvent, EVENT_GROUPS, kindsOfGroup, TONE_CLASS } from "@/lib/events";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { useSetSearch } from "@/lib/search";
import { followEvents } from "@/lib/stream";
import { serviceEnvLabel } from "@/lib/useServiceEnv";

/** One timeline row: what happened, to which service, who, when. The service name resolves through the project's envs. */
function EventRow({ org, e }: { org: string; e: ApiEvent }) {
  const v = describeEvent(e);
  const projects = useProjects(org).data;
  const envs = useServiceEnvs(org, e.project_id ?? "").data;
  const env = envs?.find((x) => x.id === e.service_env_id);
  const project = projects?.find((p) => p.id === e.project_id);
  const depId = typeof e.payload?.deployment_id === "string" ? e.payload.deployment_id : undefined;
  const href = e.project_id && env ? (depId ? paths.deployment(org, e.project_id, env.id, depId) : paths.deployments(org, e.project_id, env.id)) : undefined;
  const actor = e.actor_kind === "user" ? "a person" : e.actor_kind === "api_key" ? "an API key" : "Transform";

  return (
    <li className="flex items-start gap-3 border-b border-line px-4 py-3 last:border-0">
      <v.icon className={cn("mt-0.5 size-4 shrink-0", TONE_CLASS[v.tone])} strokeWidth={1.5} aria-hidden />
      <div className="min-w-0 flex-1">
        <div className="break-words">{v.text}</div>
        <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-muted">
          {env && project && (href ? <NavLink href={href} className="hover:text-fg hover:underline">{project.full_name.split("/")[1]} · {serviceEnvLabel(env)}</NavLink> : <span>{serviceEnvLabel(env)}</span>)}
          <span>by {actor}</span>
        </div>
      </div>
      <time dateTime={e.created_at} title={new Date(e.created_at).toLocaleString()} className="shrink-0 text-muted">{when(e.created_at)}</time>
    </li>
  );
}

/** The organization's timeline, newest first, kept current over a server-sent event stream. */
export function ActivityPage() {
  const { org = "", projectId } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const { group } = useSearch({ strict: false }) as { group?: string };
  const set = useSetSearch();
  const kinds = useMemo(() => kindsOfGroup(group), [group]);
  const q = useEvents(org, kinds, projectId);
  const [live, setLive] = useState<ApiEvent[]>([]);

  // Events that arrive while the page is open are held here and merged over the loaded pages.
  useEffect(() => {
    setLive([]);
    return followEvents(org, kinds, (e) => setLive((l) => (l.some((x) => x.id === e.id) ? l : [e, ...l])), projectId);
  }, [org, kinds, projectId]);

  const events = useMemo(() => {
    const loaded = (q.data?.pages ?? []).flatMap((p) => p.items);
    const seen = new Set(loaded.map((e) => e.id));
    return [...live.filter((e) => !seen.has(e.id)), ...loaded].sort((a, b) => b.id - a.id);
  }, [q.data, live]);

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Activity" description={projectId ? "Everything that happened to this project's services, as it happens." : "Everything that happened to this organization's services, as it happens."} />
      <div role="group" aria-label="Filter by type" className="mb-4 flex flex-wrap gap-2">
        {[{ id: undefined, label: "All" }, ...EVENT_GROUPS].map((g) => (
          <Button key={g.id ?? "all"} size="sm" variant={g.id === group ? "primary" : "secondary"} className="rounded-full" aria-pressed={g.id === group} onClick={() => set({ group: g.id })}>{g.label}</Button>
        ))}
      </div>
      <div className="overflow-hidden rounded-md bg-surface shadow-card">
        {q.isLoading ? (
          [0, 1, 2, 3, 4].map((i) => <div key={i} className="border-b border-line p-4 last:border-0"><Skeleton className="h-4 w-2/3" /></div>)
        ) : events.length === 0 ? (
          <EmptyState icon={<History />} title="Nothing yet">{group ? "No events of this type." : "Events appear here when deployments run, services change or instances restart."}</EmptyState>
        ) : (
          <ul aria-label="Events">{events.map((e) => <EventRow key={e.id} org={org} e={e} />)}</ul>
        )}
      </div>
      {q.hasNextPage && <div className="mt-4 flex justify-center"><Button variant="secondary" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? "Loading…" : "Load more"}</Button></div>}
    </div>
  );
}
