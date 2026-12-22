import { useQueries } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { Braces, Search } from "lucide-react";
import { useState } from "react";
import { get } from "@/api/client";
import { useServiceEnvs } from "@/api/hooks";
import type { EnvState, EnvVar, ServiceEnv } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { LoadError } from "@/components/app/load-error";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { DataTable } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { serviceEnvLabel } from "@/lib/useServiceEnv";
import { SecretWarnings } from "./warnings";

interface Row {
  se: ServiceEnv;
  v: EnvVar;
}

/** Every variable of a project, across its services and environments. Each row opens that service's page to change it. */
export function ProjectEnvPage() {
  const { org = "", projectId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string };
  const envs = useServiceEnvs(org, projectId);
  const states = useQueries({
    queries: (envs.data ?? []).map((e) => ({ queryKey: ["env", org, e.id], queryFn: () => get<EnvState>(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${e.id}/env`) })),
  });
  const [text, setText] = useState("");
  const [environment, setEnvironment] = useState("all");
  const all: Row[] = (envs.data ?? []).flatMap((se, i) => (states[i]?.data?.vars ?? []).map((v) => ({ se, v })));
  const rows = all
    .filter((r) => (environment === "all" || r.se.environment_name === environment) && r.v.key.toLowerCase().includes(text.trim().toLowerCase()))
    .sort((a, b) => a.v.key.localeCompare(b.v.key) || serviceEnvLabel(a.se).localeCompare(serviceEnvLabel(b.se)));
  const names = [...new Set((envs.data ?? []).map((e) => e.environment_name))];
  const failedState = states.find((s) => s.isLoadingError);

  return (
    <div className="mx-auto max-w-5xl p-6">
      <PageHeader title="Environment Variables" description="Across every service and environment of this project." actions={<Button asChild variant="secondary"><NavLink href={paths.sharedEnv(org)}>Shared Variables</NavLink></Button>} />
      <SecretWarnings org={org} projectId={projectId} />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input aria-label="Search variables" placeholder="Search by name" value={text} onChange={(e) => setText(e.target.value)} left={<Search strokeWidth={1.5} />} wrapperClassName="min-w-48 flex-1" />
        <Select label="Environment" value={environment} onChange={setEnvironment} options={[{ value: "all", label: "All Environments" }, ...names.map((n) => ({ value: n, label: n }))]} />
      </div>
      {failedState ? (
        <Card><LoadError query={failedState} what="variables" /></Card>
      ) : (
        <DataTable<Row>
          rows={rows}
          getKey={(r) => `${r.se.id}/${r.v.key}`}
          loading={envs.isLoading || states.some((s) => s.isLoading)}
          query={envs}
          what="variables"
          empty={<EmptyState icon={<Braces strokeWidth={1.5} />} title={all.length ? "No variables match" : "No environment variables"}>{all.length ? "Try another name or environment." : "Add them on a service's Environment Variables page."}</EmptyState>}
          columns={[
            { id: "key", header: "Name", sort: (r) => r.v.key, cell: (r) => <span className="font-mono text-[13px] font-medium">{r.v.key}</span> },
            { id: "where", header: "Service", sort: (r) => serviceEnvLabel(r.se), cell: (r) => <NavLink href={paths.env(org, projectId, r.se.id)} className="hover:underline">{serviceEnvLabel(r.se)}</NavLink> },
            { id: "value", header: "Value", cell: (r) => (r.v.secret ? <Pill>Secret</Pill> : <span className="block max-w-56 truncate font-mono text-[13px] text-muted">{r.v.value}</span>) },
            { id: "updated", header: "Updated", sort: (r) => r.v.updated_at, cell: (r) => <span className="text-muted">{when(r.v.updated_at)}{r.v.updated_by ? ` by ${r.v.updated_by}` : ""}</span> },
          ]}
        />
      )}
    </div>
  );
}
