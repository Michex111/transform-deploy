import { LoadErrorCard } from "@/components/app/load-error";
import { Link, useParams } from "@tanstack/react-router";
import { Moon, Server, Terminal } from "lucide-react";
import { useInstances } from "@/api/service";
import type { ServiceInstance } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { KV } from "@/components/app/kv";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";
import { SleepBanner } from "./sleep";
import { binarySize, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { INSTANCE_DOT, instanceState } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

/** What the service runs on: the instance type, how many copies are up, and each copy's host, load and restarts. */
export function ComputePage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const q = useInstances(org, selected?.id);
  const d = q.data;
  const isStatic = selected?.service_type === "static";
  const limit = d?.memory_bytes ?? undefined;

  const cols: Column<ServiceInstance>[] = [
    { id: "n", header: "Instance", sort: (i) => i.instance, cell: (i) => <span className="font-mono text-[13px]">#{i.instance}</span> },
    {
      id: "state",
      header: "State",
      sort: (i) => i.state,
      cell: (i) => (
        <span className="inline-flex items-center gap-2 capitalize">
          <span aria-hidden className={cn("size-2 rounded-full", INSTANCE_DOT[i.state] ?? INSTANCE_DOT.unknown)} />
          {instanceState(i.state)}
          {i.draining && <span className="text-muted normal-case">(draining)</span>}
        </span>
      ),
    },
    { id: "host", header: "Host", sort: (i) => i.host, cell: (i) => i.host },
    { id: "port", header: "Port", cell: (i) => <span className="num">{i.port ?? "—"}</span> },
    { id: "since", header: "Running since", sort: (i) => i.running_since ?? "", cell: (i) => (i.running_since ? <time dateTime={i.running_since} title={new Date(i.running_since).toLocaleString()}>{when(i.running_since)}</time> : "—") },
    { id: "restarts", header: "Restarts", sort: (i) => i.restarts ?? 0, className: "text-right", cell: (i) => <span className="num">{i.restarts ?? "—"}</span> },
    { id: "cpu", header: "CPU", sort: (i) => i.cpu_pct ?? 0, className: "text-right", cell: (i) => <span className="num">{i.cpu_pct == null ? "—" : `${Math.round(i.cpu_pct)}%`}</span> },
    {
      id: "mem",
      header: "Memory",
      sort: (i) => i.memory_bytes ?? 0,
      className: "text-right",
      cell: (i) => (
        <span className="num">
          {i.memory_bytes == null ? "—" : binarySize(i.memory_bytes)}
          {i.memory_bytes != null && limit ? <span className="text-muted"> · {Math.round((i.memory_bytes / limit) * 100)}%</span> : null}
        </span>
      ),
    },
    {
      id: "shell",
      header: "",
      className: "w-10 text-right",
      cell: (i) => (
        <Tooltip content="Open a shell">
          <Link to="/$org/p/$projectId/s/$se/shell" params={{ org, projectId, se }} search={{ instance: i.instance }} aria-label={`Open a shell in instance ${i.instance}`} className="inline-flex size-7 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg">
            <Terminal className="size-4" strokeWidth={1.5} />
          </Link>
        </Tooltip>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Compute" description="The instances this service runs on." />
      {selected && <SleepBanner org={org} se={selected} />}
      {q.isLoadingError ? <LoadErrorCard query={q} what="instances" /> : !selected || q.isLoading ? (
        <Skeleton className="h-64" />
      ) : isStatic ? (
        <Card><EmptyState icon={<Server strokeWidth={1.5} />} title="No instances">A static site is served from the edge, so it has nothing to run.</EmptyState></Card>
      ) : (
        <div className="grid gap-4">
          <Card role="region" aria-label="Instance type">
            <CardHeader><CardTitle>Instance type</CardTitle></CardHeader>
            <div className="grid gap-4 px-4 pb-4 sm:grid-cols-4">
              <KV label="Type">{d?.instance_type ?? "—"}</KV>
              <KV label="CPU">{d?.cpu != null ? `${d.cpu} vCPU` : "—"}</KV>
              <KV label="Memory">{d?.memory_bytes ? binarySize(d.memory_bytes) : "—"}</KV>
              <KV label="Running">
                {d?.sleep?.sleeping ? <span className="inline-flex items-center gap-1.5"><Moon className="size-3.5 text-muted" strokeWidth={1.5} aria-hidden />Asleep</span> : d ? `${d.deployed} of ${d.desired ?? d.deployed}` : "—"}
                {d?.deployment_id && d.desired != null && d.desired !== d.deployed && (
                  <span className="text-muted"> · <NavLink href={paths.deployment(org, projectId, se, d.deployment_id)} className="underline">changing</NavLink></span>
                )}
              </KV>
            </div>
          </Card>
          {d?.sleep && (
            <Card role="region" aria-label="Sleep">
              <CardHeader><CardTitle>Sleep</CardTitle></CardHeader>
              <div className="grid gap-4 px-4 pb-4 sm:grid-cols-4">
                <KV label="State">{d.sleep.sleeping ? "Sleeping" : "Awake"}</KV>
                <KV label="Sleeps after">{d.sleep.enabled ? `${d.sleep.after_min} min idle` : "Never (always on)"}</KV>
                <KV label="Median wake">{d.sleep.wake_p50_ms != null ? `${d.sleep.wake_p50_ms} ms` : "—"}</KV>
                <KV label="Wakes (24h)">{d.sleep.wakes_24h}</KV>
              </div>
            </Card>
          )}
          <DataTable
            columns={cols}
            rows={d?.instances ?? []}
            getKey={(i) => String(i.instance)}
            empty={<EmptyState icon={<Server strokeWidth={1.5} />} title="Nothing is running yet">Instances appear here once a deployment has started.</EmptyState>}
          />
          <p className="text-xs text-faint">Readings come from each host every few seconds. The page refreshes itself.</p>
        </div>
      )}
    </div>
  );
}
