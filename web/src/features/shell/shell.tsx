import { LoadErrorCard } from "@/components/app/load-error";
import { useParams, useSearch } from "@tanstack/react-router";
import { Lock, Server, Terminal as TerminalIcon } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { ApiError } from "@/api/client";
import { useOrgPlan } from "@/api/org";
import { createShellTicket, useInstances } from "@/api/service";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";
import { openShell, type ShellHandle } from "@/lib/stream";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import type { TerminalHandle } from "./terminal";

// xterm is big and only this page needs it.
const ShellTerminal = lazy(() => import("./terminal").then((m) => ({ default: m.ShellTerminal })));

type Phase = "idle" | "connecting" | "connected" | "closed";
const PHASE_DOT: Record<Phase, string> = { idle: "bg-[var(--ds-gray-600)]", connecting: "bg-amber animate-pulse", connected: "bg-teal", closed: "bg-[var(--ds-gray-600)]" };

/** A shell in one running instance: pick the instance, Connect, and type. What is typed and printed is not stored. */
export function ShellPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as { instance?: number };
  const setSearch = useSetSearch();
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const role = useRole(org);
  const plan = useOrgPlan(org);
  const insts = useInstances(org, selected?.id);
  const running = (insts.data?.instances ?? []).filter((i) => i.state === "running");
  const instance = search.instance ?? running[0]?.instance;

  const term = useRef<TerminalHandle>(null);
  const conn = useRef<ShellHandle | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const [note, setNote] = useState<string>();

  useEffect(() => () => conn.current?.close(), []);
  // Changing the instance ends the session with the old one.
  useEffect(() => {
    conn.current?.close();
    conn.current = null;
    setPhase("idle");
    setNote(undefined);
  }, [instance, selected?.id]);

  async function connect() {
    if (!selected || instance === undefined) return;
    setPhase("connecting");
    setNote(undefined);
    term.current?.clear();
    try {
      const ticket = await createShellTicket(org, selected.id, instance);
      const h = openShell(ticket, term.current?.size() ?? { cols: 80, rows: 24 }, {
        onStarted: () => {
          setPhase("connected");
          term.current?.focus();
        },
        onOutput: (b) => term.current?.write(b),
        onExit: (code) => setNote(code === 0 ? "The shell ended." : `The shell ended with exit code ${code}.`),
        onError: (_c, m) => setNote(m),
        onClose: () => {
          conn.current = null;
          setPhase("closed");
        },
      });
      conn.current = h;
    } catch (e) {
      setPhase("idle");
      toast.error(e instanceof ApiError ? e.detail || e.title : "Could not open a shell");
    }
  }

  const isStatic = selected?.service_type === "static";
  const shellInPlan = plan.data?.plan.limits.shell;
  const gate =
    isStatic ? { title: "No instances", body: "A static site is served from the edge, so there is nothing to open a shell in." }
    : plan.data && !shellInPlan ? { title: "Shells are not part of this plan", body: <>Upgrade the plan to open a shell in a running instance. See <NavLink href={paths.usage(org)} className="underline">Usage</NavLink> for what each plan includes.</> }
    : role && !atLeast(role, "developer") ? { title: "You can't open a shell", body: "Opening a shell needs the developer role or higher." }
    : insts.data && running.length === 0 ? { title: "No running instance", body: "A shell opens in a running instance. Deploy the service first, or wait for an instance to start." }
    : undefined;

  const live = phase === "connecting" || phase === "connected";
  return (
    <div className="mx-auto flex h-full max-w-6xl flex-col p-6">
      <PageHeader title="Shell" description="Open a terminal in a running instance. What is typed and printed is not stored; opening and closing a shell are recorded." />
      {insts.isLoadingError ? <LoadErrorCard query={insts} what="instances" /> : !selected || plan.isLoading || insts.isLoading ? (
        <Skeleton className="h-96" />
      ) : gate ? (
        <Card><EmptyState icon={isStatic ? <Server strokeWidth={1.5} /> : <Lock strokeWidth={1.5} />} title={gate.title}>{gate.body}</EmptyState></Card>
      ) : (
        <Card className="flex min-h-[420px] flex-1 flex-col overflow-hidden">
          <div className="flex h-12 shrink-0 items-center justify-between gap-3 px-4">
            <Select
              label="Instance"
              value={instance === undefined ? undefined : String(instance)}
              onChange={(v) => setSearch({ instance: Number(v) })}
              options={running.map((i) => ({ value: String(i.instance), label: `#${i.instance} · ${i.host}` }))}
              icon={<Server className="size-4 text-muted" strokeWidth={1.5} />}
              className="min-w-44 justify-between"
            />
            {live ? (
              <Button variant="secondary" onClick={() => conn.current?.close()}>Disconnect</Button>
            ) : (
              <Button onClick={() => void connect()}><TerminalIcon strokeWidth={1.5} /> {phase === "closed" ? "Reconnect" : "Connect"}</Button>
            )}
          </div>
          <div className="min-h-0 flex-1">
            <Suspense fallback={<Skeleton className="h-full rounded-none" />}>
              <ShellTerminal ref={term} label={`Shell in instance ${instance}`} onData={(s) => conn.current?.send(s)} onResize={(c, r) => conn.current?.resize(c, r)} />
            </Suspense>
          </div>
          <div role="status" className="flex h-9 shrink-0 items-center gap-2 border-t border-line px-4 text-muted">
            <span aria-hidden className={cn("size-2 rounded-full", PHASE_DOT[phase])} />
            <span>{{ idle: "Not connected", connecting: "Connecting…", connected: "Connected", closed: "Disconnected" }[phase]}</span>
            {note && <span className="text-fg">· {note}</span>}
          </div>
        </Card>
      )}
    </div>
  );
}
