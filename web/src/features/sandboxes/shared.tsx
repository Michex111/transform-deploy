import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import { Plus, X } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { usePlatformLimits } from "@/api/platform";
import { useSandboxMutations } from "@/api/sandbox";
import { StatusDot } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { parseDotenv } from "@/lib/dotenv";
import { ENV_MAX, MEMORY_GB, RUNTIMES, TIMEOUTS, VCPUS, envError, nameError, parsePorts, repoError, type NewSandbox, type Sandbox, type SandboxEnvInput, type SandboxEnvVar } from "@/lib/sandbox";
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

/** One line of the variables editor. `had` marks a secret that is already stored: left empty, it keeps its value. */
export interface EnvRow { key: string; value: string; secret: boolean; had?: boolean }
export const rowsOf = (env: SandboxEnvVar[]): EnvRow[] => env.map((v) => ({ key: v.key, value: v.value ?? "", secret: v.secret, had: v.secret }));
export const inputOf = (rows: EnvRow[]): SandboxEnvInput[] => rows.filter((r) => r.key.trim() !== "").map((r) => ({ key: r.key.trim(), secret: r.secret, ...(r.had && r.secret && r.value === "" ? {} : { value: r.value }) }));

/** Variables as key, value and a Secret switch. Pasting `.env` text into a name fills the rest. */
export function EnvEditor({ rows, onChange, disabled }: { rows: EnvRow[]; onChange: (r: EnvRow[]) => void; disabled?: boolean }) {
  const set = (i: number, p: Partial<EnvRow>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...p } : r)));
  const paste = (i: number, text: string) => {
    const pairs = parseDotenv(text);
    if (pairs.length === 0 || !/[=\n]/.test(text)) return false;
    const next = rows.filter((r, j) => j !== i || r.key !== "" || r.value !== "");
    for (const p of pairs) {
      const at = next.findIndex((r) => r.key === p.key);
      if (at >= 0) next[at] = { ...next[at]!, value: p.value, had: false };
      else next.push({ key: p.key, value: p.value, secret: /SECRET|TOKEN|KEY|PASSWORD/i.test(p.key) });
    }
    onChange(next);
    return true;
  };
  return (
    <div className="grid gap-2">
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-[1fr_1fr_auto_auto] items-center gap-2">
          <Input aria-label={`Variable name ${i + 1}`} className="font-mono" placeholder="NAME" disabled={disabled} value={r.key} onChange={(e) => set(i, { key: e.target.value })} onPaste={(e) => { if (paste(i, e.clipboardData.getData("text"))) e.preventDefault(); }} />
          <Input aria-label={`Variable value ${i + 1}`} className="font-mono" type={r.secret ? "password" : "text"} autoComplete="off" disabled={disabled} placeholder={r.had && r.secret ? "Unchanged" : "value"} value={r.value} onChange={(e) => set(i, { value: e.target.value })} />
          <Switch label={`Secret ${i + 1}`} checked={r.secret} disabled={disabled} onChange={(secret) => set(i, { secret, ...(secret ? {} : { had: false }) })} />
          <Button variant="ghost" size="icon" aria-label={`Remove variable ${i + 1}`} disabled={disabled} onClick={() => onChange(rows.filter((_, j) => j !== i))}><X strokeWidth={1.5} /></Button>
        </div>
      ))}
      <div><Button variant="secondary" size="sm" disabled={disabled || rows.length >= ENV_MAX} onClick={() => onChange([...rows, { key: "", value: "", secret: false }])}><Plus strokeWidth={1.5} /> Add variable</Button></div>
    </div>
  );
}

/** "Create Sandbox": a size, a runtime, a timeout, and optionally a repository to clone and ports to expose. */
export function CreateSandboxSheet({ sb, open, onOpenChange }: { sb: Sb; open: boolean; onOpenChange: (o: boolean) => void }) {
  const m = useSandboxMutations(sb.org);
  const [f, setF] = useState({ name: "", runtime: "node22", vcpu: "2", memory: "4", timeout: "30", repo: "", ref: "", ports: "" });
  const [env, setEnv] = useState<EnvRow[]>([]);
  const maxMin = usePlatformLimits(sb.org).data?.limits.sandbox_max_min;
  const timeouts = TIMEOUTS.filter((t) => maxMin === undefined || t.min <= maxMin);
  const [shown, setShown] = useState(false);
  const ports = parsePorts(f.ports);
  const error = nameError(f.name.trim()) ?? repoError(f.repo.trim()) ?? ("error" in ports ? ports.error : undefined) ?? (Number(f.memory) < Number(f.vcpu) ? "Give each vCPU at least 1 GB of memory." : undefined) ?? envError(inputOf(env));
  const set = (k: keyof typeof f) => (v: string) => setF({ ...f, [k]: v });
  const create = async () => {
    setShown(true);
    if (error || "error" in ports) return;
    const body: NewSandbox = { name: f.name.trim() || undefined, runtime: f.runtime, vcpu: Number(f.vcpu), memory_gb: Number(f.memory), timeout_min: Number(f.timeout), repo_url: f.repo.trim() || undefined, ref: f.ref.trim() || undefined, ports: ports.ports, env: inputOf(env) };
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
        <Field label="Timeout" hint="The sandbox stops when this passes."><Select label="Timeout" value={f.timeout} onChange={set("timeout")} options={timeouts.map((t) => ({ value: String(t.min), label: t.label }))} className="w-full justify-between" /></Field>
        <Field label="Git repository" hint="Optional. Cloned into /workspace."><Input aria-label="Git repository" className="font-mono" placeholder="https://github.com/acme/app" value={f.repo} onChange={(e) => set("repo")(e.target.value)} /></Field>
        {f.repo.trim() && <Field label="Branch or tag"><Input aria-label="Branch or tag" className="font-mono" placeholder="main" value={f.ref} onChange={(e) => set("ref")(e.target.value)} /></Field>}
        <Field label="Ports" hint="Optional. A public address is made for each, up to 4."><Input aria-label="Ports" className="font-mono" placeholder="3000, 8080" value={f.ports} onChange={(e) => set("ports")(e.target.value)} /></Field>
        <Field label="Environment variables" hint="Optional. Set in every shell. Mark a value Secret to hide it afterwards."><EnvEditor rows={env} onChange={setEnv} /></Field>
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Sheet>
  );
}
