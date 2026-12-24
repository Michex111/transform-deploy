import { useParams, useRouter } from "@tanstack/react-router";
import { Cog } from "lucide-react";
import { useDaemons } from "@/api/drives";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { useServiceEnvs } from "@/api/hooks";
import { EmptyState } from "@/components/app/empty-state";
import { EnvSelect } from "@/components/app/env-select";
import { PageHeader } from "@/components/app/page-header";
import { StatusDot, type Status } from "@/components/app/status-dot";
import { DataTable } from "@/components/ui/data-table";
import { useSearch } from "@tanstack/react-router";
import { when } from "@/lib/format";
import { DAEMON_STATE_LABEL, uptime, type Daemon } from "@/lib/drives";
import { paths } from "@/lib/paths";
import { useSetSearch } from "@/lib/search";

const DOT: Record<Daemon["state"], Status> = { running: "ready", degraded: "error", stopped: "canceled", building: "building" };

/** Project → Daemons: the project's services that run all the time. A row opens the service. */
export function DaemonsPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const env = (useSearch({ strict: false }) as { env?: string }).env;
  const set = useSetSearch();
  const router = useRouter();
  const range = useUrlRange("12h");
  const gates = rangeGates(usePlatformLimits(org).data?.limits);
  const q = useDaemons(org, projectId, env, range);
  const envs = [...new Set((useServiceEnvs(org, projectId).data ?? []).filter((e) => e.service_type === "container").map((e) => e.environment_name))];
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Daemons" description="Services in this project that run all the time." actions={<><EnvSelect envs={envs} value={env} onChange={(v) => set({ env: v })} /><TimeRange {...range} gates={gates} /></>} />
      <DataTable<Daemon> query={q} what="daemons"
        rows={q.data?.items ?? []}
        getKey={(d) => d.service_env_id}
        loading={q.isLoading}
        onRowClick={(d) => void router.history.push(paths.service(org, projectId, d.service_env_id))}
        rowHref={(d) => paths.service(org, projectId, d.service_env_id)}
        empty={<EmptyState icon={<Cog strokeWidth={1.5} />} title="No Daemons Configured">Container services in this project appear here once they are deployed.</EmptyState>}
        columns={[
          { id: "name", header: "Service", sort: (d) => d.service_name, cell: (d) => <span><span className="font-medium">{d.service_name}</span> <span className="text-muted">· {d.environment_name}</span></span> },
          { id: "state", header: "Status", sort: (d) => d.state, cell: (d) => <StatusDot status={DOT[d.state]} label={DAEMON_STATE_LABEL[d.state]} /> },
          { id: "inst", header: "Instances", sort: (d) => d.instances_desired, cell: (d) => <span className="num">{d.instances_running} / {d.instances_desired}<span className="ml-2 text-muted">{d.instance_type}</span></span> },
          { id: "up", header: "Uptime", cell: (d) => <span className="num">{uptime(d.running_since) || "—"}</span> },
          { id: "deploy", header: "Last deploy", sort: (d) => d.last_deploy_at ?? "", cell: (d) => <span className="text-muted">{d.last_deploy_at ? when(d.last_deploy_at) : "—"}{d.last_deploy_sha && <span className="ml-2 font-mono text-[13px]">{d.last_deploy_sha.slice(0, 7)}</span>}</span> },
          { id: "restarts", header: "Restarts", sort: (d) => d.restarts, cell: (d) => <span className="num">{d.restarts}</span> },
        ]}
      />
    </div>
  );
}
