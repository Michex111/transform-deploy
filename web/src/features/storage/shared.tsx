import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import { Database, Globe2, Lock } from "lucide-react";
import { Dialog } from "radix-ui";
import { useState, type ReactNode } from "react";
import { toast } from "sonner";
import { useBlobRegions, useStoreMutations, useStores } from "@/api/blob";
import { useProjects, useServiceEnvs } from "@/api/hooks";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Select } from "@/components/ui/select";
import { ACCESS, TOKEN_KINDS, prefixError, storeNameError, varsFor, type BlobAccess, type BlobConnectionInput, type BlobStore, type TokenKind } from "@/lib/blob";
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

/** What the user chose for a connection; `environments` stays undefined (all of them) until a box is changed. */
export interface ConnectForm {
  prefix: string;
  token: boolean;
  kind: TokenKind;
  s3: boolean;
  environments?: string[];
}
export const newConnectForm = (): ConnectForm => ({ prefix: "BLOB", token: true, kind: "read_write", s3: false });

/** The env var rows a connection will create, shown while typing the prefix. */
function VarsPreview({ f }: { f: ConnectForm }) {
  return (
    <div className="text-[13px] text-muted">
      Environment variables that will be created:
      <ul className="mt-1 font-mono text-fg">{varsFor(f.prefix || "BLOB", { token: f.token, kind: f.kind, s3: f.s3 }).map((k) => <li key={k}>{k}</li>)}</ul>
    </div>
  );
}

/** The environments of a project a connection writes to; undefined means all of them. */
function useEnvChoice(org: string, projectId: string | undefined, f: ConnectForm) {
  const names = [...new Set((useServiceEnvs(org, projectId ?? "").data ?? []).filter((e) => !e.deleted).map((e) => e.environment_name))];
  const chosen = f.environments ?? names;
  return { names, chosen, none: names.length > 0 && chosen.length === 0 };
}
export function connectError(f: ConnectForm, none: boolean) {
  return prefixError(f.prefix) ?? (none ? "Choose at least one environment." : undefined);
}
/** The request body for a connection (without the project). */
export function connectBody(f: ConnectForm): Omit<BlobConnectionInput, "project_id"> {
  return { prefix: f.prefix, token: f.token, ...(f.token ? { token_kind: f.kind } : {}), ...(f.s3 ? { s3: true } : {}), ...(f.environments ? { environments: f.environments } : {}) };
}

/** Prefix, environments, token and S3 choices of a connection, with a preview of the variables they create. */
function ConnectFields({ s, projectId, f, set }: { s: Storage; projectId: string | undefined; f: ConnectForm; set: (f: ConnectForm) => void }) {
  const envs = useEnvChoice(s.org, projectId, f);
  return (
    <>
      <Field label="Custom Environment Variable Prefix"><Input aria-label="Environment variable prefix" className="font-mono" value={f.prefix} onChange={(e) => set({ ...f, prefix: e.target.value.toUpperCase() })} /></Field>
      {envs.names.length > 0 && (
        <fieldset>
          <legend className="mb-1.5 font-medium">Environments</legend>
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            {envs.names.map((n) => (
              <label key={n} className="flex items-center gap-2"><input type="checkbox" checked={envs.chosen.includes(n)} onChange={(e) => set({ ...f, environments: e.target.checked ? envs.names.filter((x) => envs.chosen.includes(x) || x === n) : envs.chosen.filter((x) => x !== n) })} /> {n}</label>
            ))}
          </div>
          <p className="mt-1 text-[13px] text-muted">The variables are written to the services in these environments.</p>
        </fieldset>
      )}
      <label className="flex items-center gap-2"><input type="checkbox" checked={f.token} onChange={(e) => set({ ...f, token: e.target.checked })} /> Add a token env var to this connection</label>
      {f.token && <RadioCards label="Token kind" value={f.kind} onChange={(kind) => set({ ...f, kind })} options={TOKEN_KINDS} />}
      <label className="flex items-center gap-2" title={s.canAdmin ? undefined : "Only admins can create S3 keys."}><input type="checkbox" disabled={!s.canAdmin} checked={f.s3} onChange={(e) => set({ ...f, s3: e.target.checked })} /> Also add S3 credentials (access key and secret)</label>
      <VarsPreview f={f} />
    </>
  );
}

/** "Create Blob Store". With a project it also connects the new store to it (prefix and token choice). */
export function CreateBlobDialog({ s, open, onOpenChange, onBack, project }: { s: Storage; open: boolean; onOpenChange: (o: boolean) => void; onBack: () => void; project?: { id: string; name: string } }) {
  const regions = useBlobRegions(s.org).data;
  const m = useStoreMutations(s.org);
  const [name, setName] = useState(project ? `${projectShort(project.name)}-blob` : "blob-store");
  const [region, setRegion] = useState("fra1");
  const [access, setAccess] = useState<BlobAccess>("private");
  const [conn, setConn] = useState(newConnectForm);
  const [shown, setShown] = useState(false);
  const envs = useEnvChoice(s.org, project?.id, conn);
  const error = storeNameError(name) ?? (project ? connectError(conn, envs.none) : undefined);
  const create = async () => {
    setShown(true);
    if (error) return;
    try {
      const made = await m.create.mutateAsync({ name, region, access, connect: project ? { project_id: project.id, ...connectBody(conn) } : undefined });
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
        {project && <ConnectFields s={s} projectId={project.id} f={conn} set={setConn} />}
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
  const [conn, setConn] = useState(newConnectForm);
  const [shown, setShown] = useState(false);
  const projectOf = store ? pick : project?.id;
  const envs = useEnvChoice(s.org, projectOf, conn);
  const options = store ? projects.filter((p) => !store.connections.some((c) => c.project_id === p.id)).map((p) => ({ value: p.id, label: p.full_name })) : stores.filter((x) => !x.connections.some((c) => c.project_id === project?.id)).map((x) => ({ value: x.id, label: x.name }));
  const error = pick ? connectError(conn, envs.none) : store ? "Pick a project." : "Pick a store.";
  const run = async () => {
    setShown(true);
    if (error || !pick) return;
    try {
      await m.connectTo.mutateAsync({ store: store?.id ?? pick, project_id: store ? pick : project!.id, ...connectBody(conn) });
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
          {options.length === 0 ? <p className="text-muted">{store ? "Every project is already connected." : "There is no store to connect. Create one first."}</p> : <Select label={store ? "Project" : "Store"} value={pick} onChange={(v) => { setPick(v); setConn((c) => ({ ...c, environments: undefined })); }} options={options} className="w-full justify-between" />}
        </Field>
        <ConnectFields s={s} projectId={projectOf} f={conn} set={setConn} />
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Modal>
  );
}
