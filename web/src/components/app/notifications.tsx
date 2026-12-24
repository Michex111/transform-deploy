import { projectName } from "@/lib/project";
import { useParams } from "@tanstack/react-router";
import { Archive, ArchiveRestore, Bell, BellOff } from "lucide-react";
import { useState } from "react";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import type { ApiEvent } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { UnderlineTabs } from "@/components/ui/tabs";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { describeEvent, TONE_CLASS } from "@/lib/events";
import { when } from "@/lib/format";
import { useNotifications } from "@/lib/notifications";
import { paths } from "@/lib/paths";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import { NavLink } from "./nav-link";

type Tab = "inbox" | "archive";

function Item({ org, e, unread, archived, onOpen, onArchive }: { org: string; e: ApiEvent; unread: boolean; archived: boolean; onOpen: () => void; onArchive: () => void }) {
  const v = describeEvent(e);
  const projects = useProjects(org).data;
  const envs = useServiceEnvs(org, e.project_id ?? "").data;
  const env = envs?.find((x) => x.id === e.service_env_id);
  const project = projects?.find((p) => p.id === e.project_id);
  const depId = typeof e.payload?.deployment_id === "string" ? e.payload.deployment_id : undefined;
  const href = e.project_id && env ? (depId ? paths.deployment(org, e.project_id, env.id, depId) : paths.service(org, e.project_id, env.id)) : undefined;
  const label = env && project ? `${projectName(project)} · ${serviceEnvLabel(env)}` : undefined;
  const body = (
    <>
      <div className={cn("break-words", unread && "font-medium")}>{v.text}</div>
      <div className="mt-0.5 flex gap-2 text-muted">
        {label && <span className="truncate">{label}</span>}
        <time dateTime={e.created_at} title={new Date(e.created_at).toLocaleString()} className="shrink-0">{when(e.created_at)}</time>
      </div>
    </>
  );
  return (
    <li className="group flex items-start gap-3 border-b border-line px-4 py-3 last:border-0">
      <span aria-hidden className={cn("mt-1.5 size-1.5 shrink-0 rounded-full", unread ? "bg-blue" : "bg-transparent")} />
      <v.icon className={cn("mt-0.5 size-4 shrink-0", TONE_CLASS[v.tone])} strokeWidth={1.5} aria-hidden />
      {href ? <NavLink href={href} onClick={onOpen} className="min-w-0 flex-1 hover:underline">{body}</NavLink> : <div className="min-w-0 flex-1">{body}</div>}
      <Tooltip content={archived ? "Move to inbox" : "Archive"}>
        <Button variant="ghost" size="icon" aria-label={archived ? "Move to inbox" : "Archive notification"} onClick={onArchive} className="-my-1 shrink-0 opacity-0 focus-visible:opacity-100 group-hover:opacity-100">
          {archived ? <ArchiveRestore strokeWidth={1.5} /> : <Archive strokeWidth={1.5} />}
        </Button>
      </Tooltip>
    </li>
  );
}

/** The bell: what went wrong lately (failed deploys, crashes, full disks), with an unread dot, an inbox and an archive. */
export function NotificationsBell() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const n = useNotifications(org);
  const [tab, setTab] = useState<Tab>("inbox");
  const [open, setOpen] = useState(false);
  if (!org) return null;
  const list = tab === "inbox" ? n.inbox : n.archive;
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <Tooltip content="Notifications">
        <PopoverTrigger asChild>
          <Button variant="ghost" size="icon" aria-label={n.unread ? `Notifications, ${n.unread} unread` : "Notifications"} className="relative">
            <Bell strokeWidth={1.5} />
            {n.unread > 0 && <span aria-hidden className="absolute right-1.5 top-1.5 size-2 rounded-full bg-blue ring-2 ring-bg" />}
          </Button>
        </PopoverTrigger>
      </Tooltip>
      <PopoverContent side="top" align="start" className="w-[min(420px,calc(100vw-24px))]" aria-label="Notifications">
        <div className="flex items-center justify-between gap-3 border-b border-line px-4">
          <UnderlineTabs bare label="Notifications" value={tab} onChange={setTab} tabs={[{ value: "inbox", label: "Inbox" }, { value: "archive", label: "Archive" }]} />
          {tab === "inbox" && n.unread > 0 && <Button variant="ghost" size="sm" onClick={n.markAllRead}>Mark all as read</Button>}
        </div>
        <ul aria-label={tab === "inbox" ? "Inbox" : "Archive"} className="max-h-[420px] overflow-auto">
          {list.map((e) => (
            <Item key={e.id} org={org} e={e} unread={tab === "inbox" && !n.isRead(e.id)} archived={tab === "archive"} onOpen={() => { n.markRead(e.id); setOpen(false); }} onArchive={() => (tab === "inbox" ? n.archiveOne(e.id) : n.unarchiveOne(e.id))} />
          ))}
        </ul>
        {!n.loading && list.length === 0 && (
          <div className="flex flex-col items-center px-6 py-10 text-center">
            <BellOff className="mb-3 size-5 text-muted" strokeWidth={1.5} aria-hidden />
            <div className="font-medium">{tab === "inbox" ? "You're all caught up" : "Nothing archived"}</div>
            <p className="mt-1 text-muted">{tab === "inbox" ? "Failed deployments, crashes and full disks show up here." : "Archived notifications are kept here."}</p>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
