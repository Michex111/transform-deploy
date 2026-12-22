import { isMissing, LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { ChevronDown, ChevronRight, Database, Eye, File as FileIcon, FileKey, Folder, FolderPlus, MoreHorizontal, Search, Upload } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import { useBlobMutations, useBlobRegions, useBlobs, useStore, useStoreMutations } from "@/api/blob";
import { CodeTabs } from "@/components/app/code-tabs";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { StatStrip } from "@/components/app/stat-strip";
import { Steps } from "@/components/app/steps";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { ACCESS, DELETE_PHRASE, FRAMEWORKS, folderError, prefixError, quickstart, tokenKindLabel, type BlobAccess, type BlobConnection, type BlobObject, type BlobStore } from "@/lib/blob";
import { RadioCards } from "@/components/ui/radio-card";
import { bytes, number, when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { EnvLocalSheet } from "./credentials";
import { AccessPill, ConnectDialog, Modal, regionLabel, useStorage, type Storage } from "./shared";

/** The header every store page has, the numbers under it, and then the page. */
export function StoreShell({ s, children, title }: { s: Storage; children: (st: BlobStore) => ReactNode; title: string }) {
  const q = useStore(s.org, s.sid);
  const regions = useBlobRegions(s.org).data;
  const [env, setEnv] = useState(false);
  const st = q.data;
  if (q.isLoadingError && !isMissing(q.error)) return <div className="mx-auto max-w-6xl p-6"><LoadErrorCard query={q} what="this store" /></div>;
  if (q.isLoading) return <div className="mx-auto max-w-6xl p-6"><Skeleton className="h-40" /></div>;
  if (!st) return <div className="mx-auto max-w-6xl p-6"><NavLink href={paths.orgArea(s.org, "stores")} className="text-muted hover:text-fg">← All Databases</NavLink><p className="mt-4">That store does not exist.</p></div>;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <nav aria-label="Breadcrumb" className="mb-3 flex items-center gap-1.5 text-muted">
        <NavLink href={paths.orgArea(s.org, "stores")} className="hover:text-fg">← All Databases</NavLink>
        <ChevronRight className="size-3.5" strokeWidth={1.5} /> <span>Blob Store</span>
      </nav>
      <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <span className="flex size-10 items-center justify-center rounded-md bg-active"><Database className="size-5" strokeWidth={1.5} /></span>
          <h1 className="text-2xl font-semibold leading-8 tracking-[var(--tracking-title)]">{st.name}</h1>
          <AccessPill access={st.access} />
        </div>
        <div className="flex items-center gap-2">
          <Button variant="secondary" disabled={!s.canEdit} title={s.canEdit ? undefined : "Only developers can generate credentials."} onClick={() => setEnv(true)}><FileKey strokeWidth={1.5} /> .env.local</Button>
          <Button variant="secondary" onClick={() => s.go(paths.orgArea(s.org, "observability", "blob"))}><Eye strokeWidth={1.5} /> Open in Observability</Button>
        </div>
      </div>
      {env && <EnvLocalSheet s={s} st={st} open onOpenChange={(o) => !o && setEnv(false)} />}
      <StatStrip
        stats={[
          { label: "Region", value: <span className="truncate text-[15px]">{regionLabel(regions, st.region)}</span> },
          { label: "Created", value: when(st.created_at) },
          { label: "Storage", tag: "used / plan", value: `${bytes(st.size)} / ${bytes(st.limits.storage_bytes)}` },
          { label: "Simple Operations", tag: "month", value: `${number(st.simple_ops)} / ${number(st.limits.simple_ops)}` },
          { label: "Advanced Operations", tag: "month", value: `${number(st.advanced_ops)} / ${number(st.limits.advanced_ops)}` },
          { label: "Data Transfer", tag: "month", value: `${bytes(st.transfer_bytes)} / ${bytes(st.limits.transfer_bytes)}` },
        ]}
      />
      <h2 className="sr-only">{title}</h2>
      <div className="mt-6">{children(st)}</div>
    </div>
  );
}

// -- Manage Blobs ------------------------------------------------------------------------------------------------------------
function download(o: BlobObject) {
  window.open(o.url, "_blank", "noopener");
}

function ManageBlobs({ s, st }: { s: Storage; st: BlobStore }) {
  const prefix = typeof s.search.prefix === "string" ? s.search.prefix : "";
  const [text, setText] = useState("");
  const q = useBlobs(s.org, st.id, prefix, text.trim());
  const m = useBlobMutations(s.org, st.id);
  const file = useRef<HTMLInputElement>(null);
  const dir = useRef<HTMLInputElement>(null);
  const [folder, setFolder] = useState<string>();
  const [del, setDel] = useState<{ path: string; folder: boolean }>();
  const parts = prefix.split("/").filter(Boolean);
  const upload = async (files: FileList) => {
    let n = 0;
    for (const f of files) {
      try {
        await m.upload.mutateAsync({ pathname: `${prefix}${f.webkitRelativePath || f.name}`, size: f.size, content_type: f.type });
        n++;
      } catch (e) {
        toast.error(`${f.name}: ${e instanceof Error ? e.message : "could not upload"}`);
      }
    }
    if (n) toast.success(`Uploaded ${n} file${n === 1 ? "" : "s"}`);
  };
  type Row = { key: string; path: string; folder: boolean; obj?: BlobObject };
  const rows: Row[] = [...(q.data?.folders ?? []).map((f) => ({ key: f, path: f, folder: true })), ...(q.data?.items ?? []).map((o) => ({ key: o.pathname, path: o.pathname, folder: false, obj: o }))];
  return (
    <div>
      <p className="mb-3 text-muted">View and manage the blobs in this store.</p>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <Input aria-label="Search blobs" placeholder="Search by prefix or URL" left={<Search strokeWidth={1.5} />} value={text} onChange={(e) => setText(e.target.value)} wrapperClassName="min-w-60 flex-1" />
        <Button variant="secondary" disabled={!s.canEdit} onClick={() => setFolder("")}><FolderPlus strokeWidth={1.5} /> New folder</Button>
        <div className="flex">
          <Button variant="primary" className="rounded-r-none" disabled={!s.canEdit} onClick={() => file.current?.click()}><Upload strokeWidth={1.5} /> Upload</Button>
          <Menu>
            <MenuTrigger asChild><Button variant="primary" size="icon" className="rounded-l-none border-l border-bg/30" aria-label="More upload options" disabled={!s.canEdit}><ChevronDown strokeWidth={1.5} /></Button></MenuTrigger>
            <MenuContent align="end">
              <MenuItem onSelect={() => file.current?.click()}>Upload files</MenuItem>
              <MenuItem onSelect={() => dir.current?.click()}>Upload folder</MenuItem>
            </MenuContent>
          </Menu>
        </div>
        <input ref={file} type="file" multiple aria-label="Upload files" className="hidden" onChange={(e) => { if (e.target.files?.length) void upload(e.target.files); e.target.value = ""; }} />
        <input ref={dir} type="file" multiple aria-label="Upload folder" className="hidden" {...{ webkitdirectory: "", directory: "" }} onChange={(e) => { if (e.target.files?.length) void upload(e.target.files); e.target.value = ""; }} />
      </div>
      <nav aria-label="Path" className="mb-2 flex flex-wrap items-center gap-1 font-mono text-[13px]">
        <button onClick={() => s.set({ prefix: undefined })} className="rounded px-1 hover:bg-hover">{st.name}</button>
        {parts.map((p, i) => (
          <span key={i} className="flex items-center gap-1"><span className="text-muted">/</span><button onClick={() => s.set({ prefix: `${parts.slice(0, i + 1).join("/")}/` })} className="rounded px-1 hover:bg-hover">{p}</button></span>
        ))}
      </nav>
      <DataTable query={q} what="blobs"
        rows={rows}
        getKey={(r) => r.key}
        loading={q.isLoading}
        empty={<EmptyState icon={<FileIcon strokeWidth={1.5} />} title={text ? "No blobs match" : "There are no blobs in this store yet"}>{text ? "Try another prefix." : "Upload a file, or create a folder to start."}</EmptyState>}
        columns={[
          { id: "name", header: "Name", sort: (r) => (r.folder ? "0" : "1") + r.path, cell: (r) => (r.folder ? <button onClick={() => s.set({ prefix: r.path })} className="flex items-center gap-2 font-medium hover:underline"><Folder className="size-4 text-muted" strokeWidth={1.5} />{r.path.slice(prefix.length)}</button> : <span className="flex items-center gap-2 font-mono"><FileIcon className="size-4 text-muted" strokeWidth={1.5} />{r.path.slice(prefix.length)}</span>) },
          { id: "size", header: "Size", sort: (r) => r.obj?.size ?? -1, cell: (r) => <span className="num">{r.obj ? bytes(r.obj.size) : "—"}</span> },
          { id: "type", header: "Type", cell: (r) => <span className="text-muted">{r.obj?.content_type ?? "Folder"}</span> },
          { id: "at", header: "Uploaded", sort: (r) => r.obj?.uploaded_at ?? "", cell: (r) => <span className="text-muted">{r.obj ? when(r.obj.uploaded_at) : "—"}</span> },
          {
            id: "menu", header: "", className: "w-12",
            cell: (r) => (
              <Menu>
                <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${r.path.slice(prefix.length)}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  {r.obj && <MenuItem onSelect={() => void copyToast(r.obj!.url, "URL copied")}>Copy URL</MenuItem>}
                  {r.obj && <MenuItem onSelect={() => download(r.obj!)}>Download</MenuItem>}
                  <MenuItem disabled={!s.canEdit} className="text-red" onSelect={() => setDel({ path: r.path, folder: r.folder })}>Delete</MenuItem>
                </MenuContent>
              </Menu>
            ),
          },
        ]}
      />
      <NewFolder open={folder !== undefined} onOpenChange={(o) => !o && setFolder(undefined)} prefix={prefix} onMake={(name) => m.folder.mutateAsync(`${prefix}${name}`).then(() => { toast.success("Folder created"); setFolder(undefined); }, (e: Error) => toast.error(e.message))} />
      <ConfirmDialog open={!!del} onOpenChange={(o) => !o && setDel(undefined)} tone="danger" title={del?.folder ? "Delete folder?" : "Delete blob?"} description={del ? `${del.path} ${del.folder ? "and everything in it " : ""}will be deleted. This cannot be undone.` : undefined} confirmLabel="Delete" onConfirm={() => m.remove.mutateAsync(del!.path).then(() => toast.success("Deleted"))} />
    </div>
  );
}
function NewFolder({ open, onOpenChange, prefix, onMake }: { open: boolean; onOpenChange: (o: boolean) => void; prefix: string; onMake: (name: string) => void }) {
  const [name, setName] = useState("");
  const [shown, setShown] = useState(false);
  const error = folderError(name);
  return (
    <Modal open={open} onOpenChange={(o) => { onOpenChange(o); if (!o) { setName(""); setShown(false); } }} title="New folder" description={prefix ? `In ${prefix}` : "At the top of the store"} footer={<><Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button variant="primary" onClick={() => { setShown(true); if (!error) onMake(name.trim()); }}>Create</Button></>}>
      <Field label="Folder name"><Input aria-label="Folder name" value={name} onChange={(e) => setName(e.target.value)} placeholder="images" /></Field>
      {shown && error && <p role="alert" className="mt-2 text-red">{error}</p>}
    </Modal>
  );
}
export function StoreBlobs() {
  const s = useStorage();
  return <StoreShell s={s} title="Manage Blobs">{(st) => <ManageBlobs s={s} st={st} />}</StoreShell>;
}

// -- Getting Started -----------------------------------------------------------------------------------------------------------
export function StoreStart() {
  const s = useStorage();
  const [fw, setFw] = useState<string>("Next.js");
  return (
    <StoreShell s={s} title="Getting Started">
      {(st) => {
        const prefix = st.connections[0]?.prefix ?? "BLOB";
        const qs = quickstart(prefix, st.s3_endpoint, st.id);
        return (
          <div className="max-w-3xl">
            <div className="mb-4 flex items-center justify-between"><h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">Getting Started</h2><Select label="Framework" value={fw} onChange={setFw} options={FRAMEWORKS.map((f) => ({ value: f, label: f }))} className="w-44 justify-between" /></div>
            <Steps
              steps={[
                { title: "Connect the store to a project", description: st.connections.length ? `Connected to ${st.connections.map((c) => c.project_name).join(", ")}. The variables are in its services.` : "Nothing can read this store until it is connected. That writes the variables below into the project's services.", children: st.connections.length ? undefined : <NavLink href={s.storePath(st.id, "projects")} className="text-blue-text hover:underline">Connect a project</NavLink> },
                { title: "Get credentials", description: "Code needs the store id and a token. Connecting a project writes them into its services. For your own machine, generate a .env.local; for S3 clients, create an access key.", children: <div className="flex gap-4"><NavLink href={s.storePath(st.id, "keys")} className="text-blue-text hover:underline">Open Keys</NavLink><span className="text-muted">or use the .env.local button above</span></div> },
                { title: "Install the SDK", children: <CodeTabs label="Install" tabs={[{ label: "npm", code: "npm install @transform/blob" }, { label: "yarn", code: "yarn add @transform/blob" }, { label: "pnpm", code: "pnpm add @transform/blob" }]} /> },
                { title: "Read and write blobs", description: `Snippets for ${fw}.`, children: <CodeTabs label="Quickstart" tabs={Object.entries(qs).map(([label, code]) => ({ label, code }))} /> },
              ]}
            />
          </div>
        );
      }}
    </StoreShell>
  );
}

// -- Projects ----------------------------------------------------------------------------------------------------------------
function EditPrefix({ s, st, c, onClose }: { s: Storage; st: BlobStore; c: BlobConnection; onClose: () => void }) {
  const m = useStoreMutations(s.org, st.id);
  const [prefix, setPrefix] = useState(c.prefix);
  const error = prefixError(prefix);
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Edit prefix" description={`The variables in ${c.project_name} are renamed.`} footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!!error || m.prefix.isPending} onClick={() => void m.prefix.mutateAsync({ cid: c.id, prefix }).then(() => { toast.success("Prefix changed"); onClose(); }, (e: Error) => toast.error(e.message))}>Save</Button></>}>
      <Field label="Custom Environment Variable Prefix"><Input aria-label="Environment variable prefix" className="font-mono" value={prefix} onChange={(e) => setPrefix(e.target.value.toUpperCase())} /></Field>
      {error && <p role="alert" className="mt-2 text-red">{error}</p>}
    </Modal>
  );
}
export function StoreProjects() {
  const s = useStorage();
  const [connect, setConnect] = useState(false);
  const [edit, setEdit] = useState<BlobConnection>();
  const [drop, setDrop] = useState<BlobConnection>();
  const [revokeAll, setRevokeAll] = useState(false);
  return (
    <StoreShell s={s} title="Projects">
      {(st) => (
        <MutationsFor s={s} st={st}>
          {(m) => (
            <div>
              {st.connections.some((c) => c.token_kind) && (
                <div role="note" className="mb-4 flex flex-wrap items-center justify-between gap-4 rounded-md bg-amber/10 p-4 shadow-[0_0_0_1px_color-mix(in_srgb,var(--ds-amber-700)_40%,transparent)]">
                  <div><div className="font-medium">Revoke Token</div><p className="mt-0.5 text-muted">Each connected project holds a token for this store. If one leaked, revoke them all at once; the new tokens reach projects when they deploy.</p></div>
                  <Button variant="secondary" disabled={!s.canAdmin} title={s.canAdmin ? undefined : "Only admins can revoke tokens."} onClick={() => setRevokeAll(true)}>Revoke Token</Button>
                </div>
              )}
              <div className="mb-3 flex items-center justify-between gap-3">
                <div><h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">Connections</h2><p className="text-muted">These are the projects that are connected to this store.</p></div>
                <Button variant="primary" disabled={!s.canEdit} onClick={() => setConnect(true)}>Connect to Project</Button>
              </div>
              <DataTable
                rows={st.connections}
                getKey={(c) => c.id}
                empty={<EmptyState icon={<Database strokeWidth={1.5} />} title="Not connected to any project">Connect a project so its services can find this store.</EmptyState>}
                columns={[
                  { id: "project", header: "Project", sort: (c) => c.project_name, cell: (c) => <span className="font-medium">{c.project_name}</span> },
                  { id: "prefix", header: "Prefix", cell: (c) => <span className="font-mono">{c.prefix}</span> },
                  { id: "envs", header: "Environments", cell: (c) => <span className="flex flex-wrap gap-1">{c.environments.map((e) => <Pill key={e}>{e}</Pill>)}</span> },
                  { id: "token", header: "Credentials", cell: (c) => <span className="text-muted">{[c.token_kind ? `${tokenKindLabel(c.token_kind)} token` : null, c.s3 ? "S3 key" : null].filter(Boolean).join(" + ") || "Store ID only"}</span> },
                  { id: "vars", header: "Info", cell: (c) => <span className="font-mono text-[13px] text-muted">{c.vars.join(", ")}</span> },
                  {
                    id: "menu", header: "", className: "w-12",
                    cell: (c) => (
                      <Menu>
                        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${c.project_name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                        <MenuContent>
                          <MenuItem disabled={!s.canEdit} onSelect={() => setEdit(c)}>Edit prefix</MenuItem>
                          <MenuItem disabled={!s.canEdit} className="text-red" onSelect={() => setDrop(c)}>Disconnect</MenuItem>
                        </MenuContent>
                      </Menu>
                    ),
                  },
                ]}
              />
              {connect && <ConnectDialog s={s} open onOpenChange={(o) => !o && setConnect(false)} store={st} />}
              <ConfirmDialog open={revokeAll} onOpenChange={setRevokeAll} tone="danger" title="Revoke tokens?" description="The tokens of every connected project stop working now, and new ones are issued for them. Projects pick the new tokens up when they deploy, so redeploy them straight away." confirmLabel="Revoke Token" onConfirm={() => m.rotate.mutateAsync(0).then(() => toast.success("Tokens revoked and reissued"))} />
              {edit && <EditPrefix s={s} st={st} c={edit} onClose={() => setEdit(undefined)} />}
              <ConfirmDialog open={!!drop} onOpenChange={(o) => !o && setDrop(undefined)} tone="danger" title="Disconnect project?" description={drop ? `${drop.vars.join(" and ")} are removed from every service of ${drop.project_name}. Code that reads them will stop working until it is redeployed without them.` : undefined} confirmLabel="Disconnect" onConfirm={() => m.disconnect.mutateAsync(drop!.id).then(() => toast.success("Disconnected"))} />
            </div>
          )}
        </MutationsFor>
      )}
    </StoreShell>
  );
}
/** Hooks cannot be called in the render prop of StoreShell's children without a component of their own. */
function MutationsFor({ s, st, children }: { s: Storage; st: BlobStore; children: (m: ReturnType<typeof useStoreMutations>) => ReactNode }) {
  return <>{children(useStoreMutations(s.org, st.id))}</>;
}

// -- Settings ------------------------------------------------------------------------------------------------------------------
const DELAYS = [{ value: "0", label: "Immediately" }, { value: "1", label: "In 1 day" }, { value: "7", label: "In 7 days" }, { value: "30", label: "In 30 days" }];
function SettingsBody({ s, st }: { s: Storage; st: BlobStore }) {
  const m = useStoreMutations(s.org, st.id);
  const regions = useBlobRegions(s.org).data;
  const [name, setName] = useState(st.name);
  const [delay, setDelay] = useState("0");
  const [rotate, setRotate] = useState(false);
  const [remove, setRemove] = useState(false);
  const [access, setAccess] = useState<BlobAccess>(st.access);
  const [goPublic, setGoPublic] = useState(false);
  const fail = (e: Error) => toast.error(e.message);
  return (
    <div className="grid max-w-3xl gap-6">
      <FormCard title="Store Name" description="A name to tell your stores apart. Up to 32 letters, numbers, - and _." help={!s.canAdmin ? "Only admins can rename a store." : undefined} action={{ label: "Save", disabled: !s.canAdmin || name === st.name, pending: m.rename.isPending, onClick: () => void m.rename.mutateAsync(name).then(() => toast.success("Store renamed"), fail) }}>
        <Input aria-label="Store name" value={name} maxLength={32} disabled={!s.canAdmin} onChange={(e) => setName(e.target.value)} wrapperClassName="max-w-sm" />
      </FormCard>
      <FormCard title="Store Information" description="What code and support need to identify this store.">
        <dl className="grid gap-3">
          <div className="flex items-center gap-2"><dt className="w-40 text-muted">Unique Store ID</dt><dd className="font-mono">{st.id}</dd><CopyButton value={st.id} label="Copy store ID" /></div>
          <div className="flex items-center gap-2"><dt className="w-40 text-muted">Region</dt><dd>{regionLabel(regions, st.region)}</dd></div>
          <div className="flex items-center gap-2"><dt className="w-40 text-muted">S3 Endpoint</dt><dd className="font-mono text-[13px]">{st.s3_endpoint}</dd><CopyButton value={st.s3_endpoint} label="Copy S3 endpoint" /></div>
          <div className="flex items-center gap-2"><dt className="w-40 text-muted">Bucket</dt><dd className="font-mono text-[13px]">{st.id}</dd><CopyButton value={st.id} label="Copy bucket" /></div>
          <div className="flex items-center gap-2"><dt className="w-40 text-muted">Access</dt><dd><AccessPill access={st.access} /></dd></div>
        </dl>
      </FormCard>
      <FormCard title="Store Access" description="Who can read the blobs in this store." help={!s.canAdmin ? "Only admins can change access." : st.access === "public" ? "Anyone with a blob's URL can read it." : "Reads need a token or a signed URL."} action={{ label: "Save", disabled: !s.canAdmin || access === st.access, pending: m.setAccess.isPending, onClick: () => (access === "public" ? setGoPublic(true) : void m.setAccess.mutateAsync(access).then(() => toast.success("Store is now private"), fail)) }}>
        <RadioCards label="Access" value={access} onChange={setAccess} options={ACCESS} />
      </FormCard>
      <ConfirmDialog open={goPublic} onOpenChange={setGoPublic} tone="danger" title="Make this store public?" description="Every blob in it, now and later, can be read by anyone who has its URL. Writing still needs a token." confirmLabel="Make Public" onConfirm={() => m.setAccess.mutateAsync("public").then(() => toast.success("Store is now public"))} />
      <FormCard title="Rotate Credentials" tone="danger" description="Issue new read-write tokens to every connected project. The old token can stay valid for a while, so you can deploy first." help={st.token_rotated_at ? `Last rotated ${when(st.token_rotated_at)}.` : "Never rotated."} action={{ label: "Rotate Credentials", disabled: !s.canAdmin, onClick: () => setRotate(true) }}>
        <Select label="Expire the old token" value={delay} onChange={setDelay} options={DELAYS} className="w-48 justify-between" />
      </FormCard>
      <FormCard title="Delete Store" tone="danger" description="Permanently remove this store and everything in it. Projects connected to it lose the environment variables." action={{ label: "Delete Store", disabled: !s.canAdmin, onClick: () => setRemove(true) }} />
      <ConfirmDialog open={rotate} onOpenChange={setRotate} tone="danger" title="Rotate credentials?" description={`New tokens are issued for ${st.connections.length} connected project${st.connections.length === 1 ? "" : "s"}. The old token ${delay === "0" ? "stops working immediately" : `keeps working for ${delay} day${delay === "1" ? "" : "s"}`}.`} confirmLabel="Rotate" onConfirm={() => m.rotate.mutateAsync(Number(delay)).then(() => toast.success("Credentials rotated"))} />
      <ConfirmDialog
        open={remove}
        onOpenChange={setRemove}
        tone="danger"
        title="Delete this store?"
        description={st.connections.length ? <>This will remove the variables from: {st.connections.map((c) => `${c.project_name} (${c.environments.join(", ")})`).join("; ")}.</> : "Nothing is connected to it. This cannot be undone."}
        requireText={[st.name, DELETE_PHRASE]}
        confirmLabel="Delete"
        onConfirm={() => m.remove.mutateAsync([st.name, DELETE_PHRASE]).then(() => { toast.success("Store deleted"); s.go(paths.orgArea(s.org, "stores")); })}
      />
    </div>
  );
}
export function StoreSettings() {
  const s = useStorage();
  return <StoreShell s={s} title="Settings">{(st) => <SettingsBody key={st.id} s={s} st={st} />}</StoreShell>;
}
