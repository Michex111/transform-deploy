import { isMissing, LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { Camera, ChevronDown, Copy, ExternalLink, MoreHorizontal, Square, Terminal as TerminalIcon, Timer } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ApiError } from "@/api/client";
import { usePlatformLimits } from "@/api/platform";
import { createSandboxShellTicket, useSandbox, useSandboxLogs } from "@/api/sandbox";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { StatStrip } from "@/components/app/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable } from "@/components/ui/data-table";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { UnderlineTabs } from "@/components/ui/tabs";
import { cn } from "@/lib/cn";
import { logTime, when } from "@/lib/format";

import { EXTENSIONS, agentPrompt, canExtendBy, envError, runtimeLabel, timeLeft, type Sandbox } from "@/lib/sandbox";
import { openShell, type ShellHandle } from "@/lib/stream";
import type { TerminalHandle } from "@/features/shell/terminal";
import { EnvEditor, SbStatus, inputOf, rowsOf, useSb, type EnvRow, type Sb } from "./shared";
import { useSandboxActions } from "./overview";

const ShellTerminal = lazy(() => import("@/features/shell/terminal").then((m) => ({ default: m.ShellTerminal })));
type Phase = "idle" | "connecting" | "connected" | "closed";
const DOT: Record<Phase, string> = { idle: "bg-[var(--ds-gray-600)]", connecting: "bg-amber animate-pulse", connected: "bg-teal", closed: "bg-[var(--ds-gray-600)]" };

/** A shell in the sandbox: Connect, and type. The same terminal and ticket flow as a service's shell. */
function SandboxShell({ sb, s }: { sb: Sb; s: Sandbox }) {
  const term = useRef<TerminalHandle>(null);
  const conn = useRef<ShellHandle | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const [note, setNote] = useState<string>();
  useEffect(() => () => conn.current?.close(), []);
  useEffect(() => {
    if (s.status !== "running") conn.current?.close();
  }, [s.status]);
  async function connect() {
    setPhase("connecting");
    setNote(undefined);
    term.current?.clear();
    try {
      const ticket = await createSandboxShellTicket(sb.org, s.id);
      conn.current = openShell(ticket, term.current?.size() ?? { cols: 80, rows: 24 }, {
        onStarted: () => { setPhase("connected"); term.current?.focus(); },
        onOutput: (b) => term.current?.write(b),
        onExit: (code) => setNote(code === 0 ? "The shell ended." : `The shell ended with exit code ${code}.`),
        onError: (_c, m) => setNote(m),
        onClose: () => { conn.current = null; setPhase("closed"); },
      });
    } catch (e) {
      setPhase("idle");
      toast.error(e instanceof ApiError ? e.detail || e.title : "Could not open a shell");
    }
  }
  if (s.status !== "running") return <Card><EmptyState icon={<Square strokeWidth={1.5} />} title="This sandbox is stopped">Start a new sandbox, or one from a snapshot, to open a shell.</EmptyState></Card>;
  const live = phase === "connecting" || phase === "connected";
  return (
    <Card className="flex min-h-[380px] flex-col overflow-hidden">
      <div className="flex h-12 shrink-0 items-center justify-between gap-3 px-4">
        <span className="text-muted">/workspace</span>
        {live ? <Button variant="secondary" onClick={() => conn.current?.close()}>Disconnect</Button> : <Button disabled={!sb.canEdit} onClick={() => void connect()}><TerminalIcon strokeWidth={1.5} /> {phase === "closed" ? "Reconnect" : "Connect"}</Button>}
      </div>
      <div className="min-h-0 flex-1">
        <Suspense fallback={<Skeleton className="h-full rounded-none" />}>
          <ShellTerminal ref={term} label={`Shell in ${s.name}`} onData={(x) => conn.current?.send(x)} onResize={(c, r) => conn.current?.resize(c, r)} />
        </Suspense>
      </div>
      <div role="status" className="flex h-9 shrink-0 items-center gap-2 border-t border-line px-4 text-muted">
        <span aria-hidden className={cn("size-2 rounded-full", DOT[phase])} />
        <span>{{ idle: "Not connected", connecting: "Connecting…", connected: "Connected", closed: "Disconnected" }[phase]}</span>
        {note && <span className="text-fg">· {note}</span>}
      </div>
    </Card>
  );
}

function SandboxLogs({ sb, s }: { sb: Sb; s: Sandbox }) {
  const q = useSandboxLogs(sb.org, s.id, s.status);
  return (
    <Card>
      {q.isLoadingError ? <LoadErrorCard query={q} what="the logs" /> : q.isLoading ? <Skeleton className="m-4 h-32" /> : (
        <ol aria-label="Sandbox log" className="p-3 font-mono text-[13px] leading-6">
          {(q.data ?? []).map((l, i) => <li key={i} className="flex gap-3"><span className="shrink-0 text-faint">{logTime(l.t)}</span><span className={l.stream === "stderr" ? "text-red" : undefined}>{l.text}</span></li>)}
        </ol>
      )}
    </Card>
  );
}

function SandboxPorts({ s }: { s: Sandbox }) {
  return (
    <DataTable
      rows={s.ports}
      getKey={(p) => String(p.port)}
      empty={<EmptyState icon={<ExternalLink strokeWidth={1.5} />} title="No ports exposed">Ports are chosen when a sandbox is created, and each gets a public address.</EmptyState>}
      columns={[
        { id: "port", header: "Port", sort: (p) => p.port, cell: (p) => <span className="num font-medium">{p.port}</span> },
        { id: "url", header: "Address", cell: (p) => <span className={cn("font-mono", s.status !== "running" && "text-muted line-through")}>{p.url}</span> },
        { id: "act", header: "", className: "w-24", cell: (p) => <span className="flex justify-end"><CopyButton value={p.url} label={`Copy address of port ${p.port}`} />{s.status === "running" && <Button variant="ghost" size="icon" asChild aria-label={`Open port ${p.port}`}><a href={p.url} target="_blank" rel="noreferrer"><ExternalLink strokeWidth={1.5} /></a></Button>}</span> },
      ]}
    />
  );
}

/** The variables every shell of this sandbox starts with. Saving applies to shells opened afterwards. */
function SandboxEnv({ sb, s }: { sb: Sb; s: Sandbox }) {
  const a = useSandboxActions(sb);
  const [rows, setRows] = useState<EnvRow[] | undefined>();
  const shown = rows ?? rowsOf(s.env);
  const error = envError(inputOf(shown));
  const dirty = rows !== undefined;
  const save = () => a.m.setEnv.mutate({ id: s.id, env: inputOf(shown) }, { onSuccess: () => { toast.success("Variables saved"); setRows(undefined); }, onError: (e) => toast.error(e instanceof Error ? e.message : "Could not save") });
  return (
    <Card className="p-4">
      <p className="mb-3 text-muted">Set in every shell of this sandbox. A shell that is already open keeps the values it started with. Secret values are hidden once saved.</p>
      {shown.length === 0 && <p className="mb-3">No variables yet.</p>}
      <EnvEditor rows={shown} onChange={setRows} disabled={!sb.canEdit} />
      {dirty && error && <p role="alert" className="mt-3 text-red">{error}</p>}
      <div className="mt-4 flex justify-end gap-2">
        <Button variant="secondary" disabled={!dirty} onClick={() => setRows(undefined)}>Discard</Button>
        <Button variant="primary" disabled={!sb.canEdit || !dirty || !!error || a.m.setEnv.isPending} onClick={save}>Save</Button>
      </div>
    </Card>
  );
}

const TABS = [{ value: "shell", label: "Shell" }, { value: "logs", label: "Logs" }, { value: "ports", label: "Ports" }, { value: "env", label: "Environment" }] as const;
type Tab = (typeof TABS)[number]["value"];

export function SandboxDetail() {
  const sb = useSb();
  const q = useSandbox(sb.org, sb.sbid);
  const a = useSandboxActions(sb);
  const maxMin = usePlatformLimits(sb.org).data?.limits.sandbox_max_min;
  const [stop, setStop] = useState(false);
  const [del, setDel] = useState(false);
  const s = q.data;
  const tab: Tab = (TABS.find((t) => t.value === sb.search.tab)?.value ?? "shell") as Tab;
  if (q.isLoadingError && !isMissing(q.error)) return <div className="mx-auto max-w-6xl p-6"><LoadErrorCard query={q} what="this sandbox" /></div>;
  if (q.isLoading) return <div className="mx-auto max-w-6xl p-6"><Skeleton className="h-64" /></div>;
  if (!s) return <div className="mx-auto max-w-6xl p-6"><NavLink href={sb.base} className="text-muted hover:text-fg">← All Sandboxes</NavLink><p className="mt-4">That sandbox does not exist.</p></div>;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <NavLink href={sb.base} className="mb-2 inline-block text-muted hover:text-fg">← All Sandboxes</NavLink>
      <PageHeader
        title={<span className="flex items-center gap-3">{s.name} <span className="text-base font-normal"><SbStatus sb={s} /></span></span>}
        actions={
          <>
            <Button variant="secondary" disabled={!sb.canEdit || s.status !== "running"} onClick={() => setStop(true)}><Square strokeWidth={1.5} /> Stop</Button>
            <Button variant="secondary" disabled={!sb.canEdit || a.m.snapshot.isPending} onClick={() => a.snapshot(s)}><Camera strokeWidth={1.5} /> Snapshot</Button>
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" disabled={!sb.canEdit || s.status !== "running"}><Timer strokeWidth={1.5} /> Extend <ChevronDown strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                {EXTENSIONS.map((x) => (
                  <MenuItem key={x.min} disabled={!canExtendBy(s, maxMin, x.min)} onSelect={() => a.m.extend.mutate({ id: s.id, minutes: x.min }, { onSuccess: () => toast.success(`Added ${x.label}`), onError: (e) => toast.error(e instanceof Error ? e.message : "Could not extend") })}>Add {x.label}</MenuItem>
                ))}
              </MenuContent>
            </Menu>
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More sandbox actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => copyToast(agentPrompt(s), "Prompt copied")}><Copy strokeWidth={1.5} /> Copy Prompt for Agent</MenuItem>
                <MenuItem disabled={!sb.canEdit} className="text-red" onSelect={() => setDel(true)}>Delete</MenuItem>
              </MenuContent>
            </Menu>
          </>
        }
      />
      <StatStrip
        stats={[
          { label: "Runtime", value: runtimeLabel(s.runtime) },
          { label: "vCPUs", value: String(s.vcpu) },
          { label: "Memory", value: `${s.memory_gb} GB` },
          { label: "Created", value: when(s.created_at) },
          { label: s.status === "running" ? "Time left" : "Stopped", value: s.status === "running" ? timeLeft(s) : s.stopped_reason === "timeout" ? "Timed out" : "On request" },
          { label: "Source", value: <span className="truncate font-mono text-[13px]">{s.repo_url?.replace("https://", "") ?? (s.snapshot_id ? s.snapshot_id : "Empty")}</span> },
        ]}
      />
      <div className="mt-6"><UnderlineTabs label="Sandbox" value={tab} onChange={(v) => sb.set({ tab: v === "shell" ? undefined : v })} tabs={TABS.map((t) => ({ value: t.value, label: t.label }))} /></div>
      <div className="mt-4">{tab === "shell" ? <SandboxShell sb={sb} s={s} /> : tab === "logs" ? <SandboxLogs sb={sb} s={s} /> : tab === "env" ? <SandboxEnv key={s.id} sb={sb} s={s} /> : <SandboxPorts s={s} />}</div>
      <ConfirmDialog open={stop} onOpenChange={setStop} title="Stop sandbox?" description={`${s.name} stops now. Its files are gone unless you take a snapshot first.`} confirmLabel="Stop" tone="danger" onConfirm={() => a.stop(s)} />
      <ConfirmDialog open={del} onOpenChange={setDel} title="Delete sandbox?" description={`${s.name} is removed. Snapshots of it stay.`} confirmLabel="Delete" tone="danger" onConfirm={() => a.remove(s).then(() => sb.go(sb.base))} />
    </div>
  );
}
