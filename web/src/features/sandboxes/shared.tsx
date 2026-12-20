import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { useSandboxMutations } from "@/api/sandbox";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { MEMORY_GB, RUNTIMES, TIMEOUTS, VCPUS, nameError, parsePorts, repoError, type NewSandbox, type Sandbox } from "@/lib/sandbox";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";

/** Where a sandbox page is and what the viewer may do. */
export function useSb() {
  const { org = "", sbid = "" } = useParams({ strict: false }) as { org?: string; sbid?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const router = useRouter();
  const role = useRole(org);
  return {
    org, sbid, search, set, router,
    canEdit: atLeast(role, "developer"),
    base: paths.orgArea(org, "sandboxes"),
    open: (id: string, tab?: string) => void router.history.push(`${paths.orgArea(org, "sandboxes")}/${id}${tab ? `?tab=${tab}` : ""}`),
    go: (to: string) => void router.history.push(to),
  };
}
export type Sb = ReturnType<typeof useSb>;

export const SbStatus = ({ sb }: { sb: Pick<Sandbox, "status"> }) => <StatusDot status={sb.status === "running" ? "ready" : "canceled"} label={sb.status === "running" ? "Running" : "Stopped"} />;

/** "Create Sandbox": a size, a runtime, a timeout, and optionally a repository to clone and ports to expose. */
export function CreateSandboxSheet({ sb, open, onOpenChange }: { sb: Sb; open: boolean; onOpenChange: (o: boolean) => void }) {
  const m = useSandboxMutations(sb.org);
  const [f, setF] = useState({ name: "", runtime: "node22", vcpu: "2", memory: "4", timeout: "30", repo: "", ref: "", ports: "" });
  const [shown, setShown] = useState(false);
  const ports = parsePorts(f.ports);
  const error = nameError(f.name.trim()) ?? repoError(f.repo.trim()) ?? ("error" in ports ? ports.error : undefined) ?? (Number(f.memory) < Number(f.vcpu) ? "Give each vCPU at least 1 GB of memory." : undefined);
  const set = (k: keyof typeof f) => (v: string) => setF({ ...f, [k]: v });
  const create = async () => {
    setShown(true);
    if (error || "error" in ports) return;
    const body: NewSandbox = { name: f.name.trim() || undefined, runtime: f.runtime, vcpu: Number(f.vcpu), memory_gb: Number(f.memory), timeout_min: Number(f.timeout), repo_url: f.repo.trim() || undefined, ref: f.ref.trim() || undefined, ports: ports.ports };
    try {
      const made = await m.create.mutateAsync(body);
      toast.success("Sandbox created");
      onOpenChange(false);
      sb.open(made.id);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not create the sandbox");
    }
  };
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Create Sandbox" description="A clean machine that stops by itself when the timeout passes." footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" disabled={m.create.isPending} onClick={() => void create()}>Create Sandbox</Button></>}>
      <div className="grid gap-4 py-2">
        <Field label="Name" hint="Optional. A name is made up when you leave it empty."><Input aria-label="Name" value={f.name} maxLength={32} placeholder="build-check" onChange={(e) => set("name")(e.target.value)} /></Field>
        <Field label="Runtime"><Select label="Runtime" value={f.runtime} onChange={set("runtime")} options={RUNTIMES.map((r) => ({ value: r.id, label: r.label }))} className="w-full justify-between" /></Field>
        <div className="grid grid-cols-2 gap-4">
          <Field label="vCPUs"><Select label="vCPUs" value={f.vcpu} onChange={set("vcpu")} options={VCPUS.map((v) => ({ value: String(v), label: String(v) }))} className="w-full justify-between" /></Field>
          <Field label="Memory"><Select label="Memory" value={f.memory} onChange={set("memory")} options={MEMORY_GB.map((v) => ({ value: String(v), label: `${v} GB` }))} className="w-full justify-between" /></Field>
        </div>
        <Field label="Timeout" hint="The sandbox stops when this passes."><Select label="Timeout" value={f.timeout} onChange={set("timeout")} options={TIMEOUTS.map((t) => ({ value: String(t.min), label: t.label }))} className="w-full justify-between" /></Field>
        <Field label="Git repository" hint="Optional. Cloned into /workspace."><Input aria-label="Git repository" className="font-mono" placeholder="https://github.com/acme/app" value={f.repo} onChange={(e) => set("repo")(e.target.value)} /></Field>
        {f.repo.trim() && <Field label="Branch or tag"><Input aria-label="Branch or tag" className="font-mono" placeholder="main" value={f.ref} onChange={(e) => set("ref")(e.target.value)} /></Field>}
        <Field label="Ports" hint="Optional. A public address is made for each, up to 4."><Input aria-label="Ports" className="font-mono" placeholder="3000, 8080" value={f.ports} onChange={(e) => set("ports")(e.target.value)} /></Field>
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Sheet>
  );
}
