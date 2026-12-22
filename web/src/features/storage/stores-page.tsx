import { useCreateParam } from "@/lib/use-create-param";
import { Database, Plus, Search } from "lucide-react";
import { useState } from "react";
import { useStores } from "@/api/blob";
import { useBlobRegions } from "@/api/blob";
import { useProjects } from "@/api/hooks";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { DataTable } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { bytes } from "@/lib/format";
import { AccessPill, BrowseDialog, ConnectDialog, CreateBlobDialog, regionLabel, useStorage } from "./shared";

/**
 * The org's Storage page lists every store; a project's lists the ones connected to it, and adds "Connect Database".
 * Create Database opens Browse Storage, then the form for the kind chosen.
 */
export function StoresPage() {
  const s = useStorage();
  const q = useStores(s.org, s.projectId);
  const regions = useBlobRegions(s.org).data;
  const projects = useProjects(s.org).data;
  const project = s.projectId ? projects?.find((p) => p.id === s.projectId) : undefined;
  const [text, setText] = useState("");
  const [type, setType] = useState("all");
  const [step, setStep] = useState<"none" | "browse" | "create" | "connect">("none");
  useCreateParam(() => setStep("browse"), s.canEdit);
  const limit = q.data?.limit;
  const rows = (q.data?.items ?? []).filter((x) => (type === "all" || type === "blob") && (!text.trim() || x.name.toLowerCase().includes(text.trim().toLowerCase())));
  const atLimit = !s.projectId && limit !== undefined && (q.data?.items.length ?? 0) >= limit;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title={s.projectId ? "Connect to a Database" : "Storage"} description={s.projectId ? "You can connect to existing Databases from this team, or create a new one and connect it to this project." : "Databases and stores you can connect to your projects."} />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input aria-label="Search stores" placeholder="Search…" left={<Search strokeWidth={1.5} />} value={text} onChange={(e) => setText(e.target.value)} wrapperClassName="min-w-60 flex-1" />
        <Select label="Type" value={type} onChange={setType} options={[{ value: "all", label: "All Types" }, { value: "blob", label: "Blob" }]} className="min-w-32 justify-between" />
        {s.projectId && <Button variant="secondary" disabled={!s.canEdit} onClick={() => setStep("connect")}>Connect Database</Button>}
        <Button variant="primary" disabled={!s.canEdit || atLimit} title={atLimit ? `Your plan allows ${limit} store${limit === 1 ? "" : "s"}.` : undefined} onClick={() => setStep("browse")}><Plus strokeWidth={1.5} /> Create Database</Button>
      </div>
      <DataTable query={q} what="stores"
        rows={rows}
        getKey={(r) => r.id}
        loading={q.isLoading}
        onRowClick={(r) => s.go(s.storePath(r.id))}
        rowHref={(r) => s.storePath(r.id)}
        empty={<EmptyState icon={<Database strokeWidth={1.5} />} title={text || type !== "all" ? "No stores match" : "No databases yet"}>{text || type !== "all" ? "Try another name or type." : s.projectId ? "Connect a database to this project or create a database to get started." : "Create a database to get started."}</EmptyState>}
        columns={[
          { id: "name", header: "Name", sort: (r) => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
          { id: "type", header: "Type", cell: () => <Pill>Blob</Pill> },
          { id: "region", header: "Region", cell: (r) => <span className="text-muted">{regionLabel(regions, r.region)}</span> },
          { id: "access", header: "Access", cell: (r) => <AccessPill access={r.access} /> },
          { id: "size", header: "Size", sort: (r) => r.size, cell: (r) => <span className="num">{bytes(r.size)}</span> },
          { id: "projects", header: "Projects", cell: (r) => <span className="text-muted">{r.connections.length === 0 ? "None" : r.connections.map((c) => c.project_name.split("/").pop()).join(", ")}</span> },
        ]}
      />
      {limit !== undefined && !s.projectId && <p className="mt-2 text-[13px] text-muted">Blob stores: {q.data?.items.length ?? 0} of {limit}</p>}
      <BrowseDialog open={step === "browse"} onOpenChange={(o) => !o && setStep("none")} onContinue={() => setStep("create")} />
      {step === "create" && <CreateBlobDialog s={s} open onOpenChange={(o) => !o && setStep("none")} onBack={() => setStep("browse")} project={project ? { id: project.id, name: project.full_name } : undefined} />}
      {step === "connect" && s.projectId && <ConnectDialog s={s} open onOpenChange={(o) => !o && setStep("none")} project={{ id: s.projectId, name: project?.full_name ?? "" }} />}
    </div>
  );
}
