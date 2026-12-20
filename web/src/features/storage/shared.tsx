import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import { Database, Globe2, Lock } from "lucide-react";
import { Dialog } from "radix-ui";
import { useState, type ReactNode } from "react";
import { toast } from "sonner";
import { useBlobRegions, useStoreMutations, useStores } from "@/api/blob";
import { useProjects } from "@/api/hooks";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Select } from "@/components/ui/select";
import { ACCESS, prefixError, storeNameError, varsFor, type BlobAccess, type BlobStore } from "@/lib/blob";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";

/** Where a storage page is (org, project, or one store) and what the viewer may do. */
export function useStorage() {
  const { org = "", projectId, sid = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; sid?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const router = useRouter();
  const role = useRole(org);
  return {
    org, projectId, sid, search, set, router,
    canEdit: atLeast(role, "developer"),
    canAdmin: atLeast(role, "admin"),
    storePath: (id: string, sub = "") => paths.orgArea(org, `stores/blob/${id}`, sub),
    go: (to: string) => void router.history.push(to),
  };
}
export type Storage = ReturnType<typeof useStorage>;

export const AccessPill = ({ access }: { access: BlobAccess }) => (
  <Pill>{access === "private" ? <Lock className="size-3" strokeWidth={1.5} /> : <Globe2 className="size-3" strokeWidth={1.5} />} {access === "private" ? "Private" : "Public"}</Pill>
);
export const regionLabel = (regions: { id: string; label: string }[] | undefined, id: string) => regions?.find((r) => r.id === id)?.label ?? id;

const shell = "td-dialog fixed left-1/2 top-[10vh] z-50 max-h-[80vh] w-[min(520px,calc(100vw-32px))] -translate-x-1/2 overflow-auto rounded-lg bg-surface p-6 shadow-popover outline-none";
export function Modal({ open, onOpenChange, title, description, children, footer }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description?: ReactNode; children: ReactNode; footer: ReactNode }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className={shell}>
          <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
          {description ? <Dialog.Description className="mt-1 text-muted">{description}</Dialog.Description> : <Dialog.Description className="sr-only">{title}</Dialog.Description>}
          <div className="mt-4">{children}</div>
          <div className="mt-6 flex justify-end gap-2">{footer}</div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

const PROVIDERS = ["Redis", "Neon", "AWS", "Upstash", "Supabase"];
/** "Browse Storage": what can be created. Only Blob is built; the rest are listed so the page matches what people expect. */
export function BrowseDialog({ open, onOpenChange, onContinue }: { open: boolean; onOpenChange: (o: boolean) => void; onContinue: () => void }) {
  const [pick, setPick] = useState("blob");
  return (
    <Modal open={open} onOpenChange={onOpenChange} title="Browse Storage" description="Create databases and stores that you can connect to your projects." footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" disabled={pick !== "blob"} onClick={onContinue}>Continue</Button></>}>
      <div role="radiogroup" aria-label="Kind of store" className="grid gap-2">
        {[{ id: "config", title: "Global Config", text: "Ultra-low latency reads", off: true }, { id: "blob", title: "Blob", text: "Fast object storage", off: false }].map((o) => (
          <button key={o.id} role="radio" aria-checked={pick === o.id} disabled={o.off} onClick={() => setPick(o.id)} className={`flex items-center gap-3 rounded-md p-3 text-left disabled:opacity-50 ${pick === o.id ? "bg-blue/10 shadow-[0_0_0_1px_var(--ds-blue-700)]" : "shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover"}`}>
            <Database className="size-5 text-muted" strokeWidth={1.5} />
            <span className="flex-1"><span className="block font-medium">{o.title}</span><span className="text-muted">{o.text}</span></span>
            {o.off && <Pill>Coming soon</Pill>}
          </button>
        ))}
      </div>
      <div className="mt-4 text-[13px] font-medium text-muted">Marketplace Database Providers</div>
      <ul className="mt-2 flex flex-wrap gap-2">{PROVIDERS.map((p) => <li key={p}><Pill>{p} · Coming soon</Pill></li>)}</ul>
    </Modal>
  );
}

const projectShort = (full: string) => full.split("/").pop() ?? full;

/** The env var rows a connection will create, shown while typing the prefix. */
function VarsPreview({ prefix, token }: { prefix: string; token: boolean }) {
  return (
    <div className="text-[13px] text-muted">
      Environment variables that will be created:
      <ul className="mt-1 font-mono text-fg">{varsFor(prefix || "BLOB", token).map((k) => <li key={k}>{k}</li>)}</ul>
    </div>
  );
}

/** "Create Blob Store". With a project it also connects the new store to it (prefix and token choice). */
export function CreateBlobDialog({ s, open, onOpenChange, onBack, project }: { s: Storage; open: boolean; onOpenChange: (o: boolean) => void; onBack: () => void; project?: { id: string; name: string } }) {
  const regions = useBlobRegions(s.org).data;
  const m = useStoreMutations(s.org);
  const [name, setName] = useState(project ? `${projectShort(project.name)}-blob` : "blob-store");
  const [region, setRegion] = useState("fra1");
  const [access, setAccess] = useState<BlobAccess>("private");
  const [prefix, setPrefix] = useState("BLOB");
  const [token, setToken] = useState(true);
  const [shown, setShown] = useState(false);
  const error = storeNameError(name) ?? (project ? prefixError(prefix) : undefined);
  const create = async () => {
    setShown(true);
    if (error) return;
    try {
      const made = await m.create.mutateAsync({ name, region, access, connect: project ? { project_id: project.id, prefix, token } : undefined });
      toast.success("Blob store created");
      onOpenChange(false);
      s.go(s.storePath(made.id));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not create the store");
    }
  };
  return (
    <Modal open={open} onOpenChange={onOpenChange} title="Create Blob Store" footer={<><Button variant="secondary" onClick={onBack}>Go Back</Button><Button variant="primary" disabled={m.create.isPending} onClick={() => void create()}>Create</Button></>}>
      <div className="grid gap-4">
        <Field label="Store Name"><Input aria-label="Store Name" value={name} maxLength={32} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label="Region" hint="You can't change the region after the store is created.">
          <Select label="Region" value={region} onChange={setRegion} options={(regions ?? []).map((r) => ({ value: r.id, label: r.label }))} className="w-full justify-between" />
        </Field>
        <div>
          <div className="mb-2 font-medium">Access</div>
          <RadioCards label="Access" value={access} onChange={setAccess} options={ACCESS} />
          {access === "public" && <p role="note" className="mt-2 text-amber">Anyone with the URL can access public blobs.</p>}
        </div>
        {project && (
          <>
            <Field label="Custom Environment Variable Prefix"><Input aria-label="Environment variable prefix" className="font-mono" value={prefix} onChange={(e) => setPrefix(e.target.value.toUpperCase())} /></Field>
            <VarsPreview prefix={prefix} token={token} />
            <label className="flex items-center gap-2"><input type="checkbox" checked={token} onChange={(e) => setToken(e.target.checked)} /> Add a read-write token env var to this connection</label>
          </>
        )}
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Modal>
  );
}

/** Connect an existing store to a project (from the project's Storage page) or an existing project to this store (from the store's Projects page). */
export function ConnectDialog({ s, open, onOpenChange, project, store }: { s: Storage; open: boolean; onOpenChange: (o: boolean) => void; project?: { id: string; name: string }; store?: BlobStore }) {
  const stores = useStores(s.org).data?.items ?? [];
  const projects = useProjects(s.org).data ?? [];
  const m = useStoreMutations(s.org, store?.id);
  const [pick, setPick] = useState<string>();
  const [prefix, setPrefix] = useState("BLOB");
  const [token, setToken] = useState(true);
  const [shown, setShown] = useState(false);
  const options = store ? projects.filter((p) => !store.connections.some((c) => c.project_id === p.id)).map((p) => ({ value: p.id, label: p.full_name })) : stores.filter((x) => !x.connections.some((c) => c.project_id === project?.id)).map((x) => ({ value: x.id, label: x.name }));
  const error = pick ? prefixError(prefix) : store ? "Pick a project." : "Pick a store.";
  const run = async () => {
    setShown(true);
    if (error || !pick) return;
    try {
      await m.connectTo.mutateAsync({ store: store?.id ?? pick, project_id: store ? pick : project!.id, prefix, token });
      toast.success("Connected");
      onOpenChange(false);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not connect");
    }
  };
  return (
    <Modal open={open} onOpenChange={onOpenChange} title={store ? "Connect to Project" : "Connect Database"} description={store ? `Give a project's services access to ${store.name}.` : "Give this project's services access to an existing store."} footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" disabled={m.connectTo.isPending} onClick={() => void run()}>Connect</Button></>}>
      <div className="grid gap-4">
        <Field label={store ? "Project" : "Store"}>
          {options.length === 0 ? <p className="text-muted">{store ? "Every project is already connected." : "There is no store to connect. Create one first."}</p> : <Select label={store ? "Project" : "Store"} value={pick} onChange={setPick} options={options} className="w-full justify-between" />}
        </Field>
        <Field label="Custom Environment Variable Prefix"><Input aria-label="Environment variable prefix" className="font-mono" value={prefix} onChange={(e) => setPrefix(e.target.value.toUpperCase())} /></Field>
        <VarsPreview prefix={prefix} token={token} />
        <label className="flex items-center gap-2"><input type="checkbox" checked={token} onChange={(e) => setToken(e.target.checked)} /> Add a read-write token env var to this connection</label>
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Modal>
  );
}
