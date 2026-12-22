import { MoreHorizontal, Plus, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { useRedirectMutations, useRedirects } from "@/api/cdn";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { REDIRECT_STATUSES, STATUS_LABEL, parseRedirectCsv, redirectError, type Redirect } from "@/lib/cdn";
import { CornerDownRight } from "lucide-react";
import { useCdn, type Cdn } from "./shared";

const blank = (): Omit<Redirect, "id"> => ({ source: "", destination: "", status: 308, case_sensitive: false });

function RedirectSheet({ cdn, id, list }: { cdn: Cdn; id: string; list: Redirect[] }) {
  const m = useRedirectMutations(cdn.org, cdn.se);
  const existing = id === "new" ? undefined : list.find((r) => r.id === id);
  const [r, setR] = useState<Omit<Redirect, "id">>(() => (existing ? { source: existing.source, destination: existing.destination, status: existing.status, case_sensitive: existing.case_sensitive } : blank()));
  const [shown, setShown] = useState(false);
  const error = redirectError(r);
  const close = () => cdn.set({ redirect: undefined });
  const save = async () => {
    setShown(true);
    if (error) return;
    try {
      const body = { ...r, source: r.source.trim(), destination: r.destination.trim() };
      await (existing ? m.update.mutateAsync({ ...body, id: existing.id }) : m.create.mutateAsync(body));
      toast.success(existing ? "Redirect saved" : "Redirect added");
      close();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not save the redirect");
    }
  };
  return (
    <Sheet open onOpenChange={(o) => !o && close()} title={existing ? "Edit Redirect" : "Add Redirect"} description="Applies at once, without a new deployment." footer={<><Button variant="secondary" onClick={close}>Cancel</Button><Button variant="primary" disabled={m.create.isPending || m.update.isPending} onClick={() => void save()}>{existing ? "Save" : "Add Redirect"}</Button></>}>
      <div className="grid gap-4 py-2">
        <Field label="Source" hint="A path. Use :name for a part and * for the rest, like /blog/:slug or /docs/*."><Input aria-label="Source" className="font-mono" placeholder="/old-page" value={r.source} onChange={(e) => setR({ ...r, source: e.target.value })} /></Field>
        <Field label="Destination" hint="A path on this site, or a full address. It can use the source's :names."><Input aria-label="Destination" className="font-mono" placeholder="/new-page" value={r.destination} onChange={(e) => setR({ ...r, destination: e.target.value })} /></Field>
        <Field label="Status"><Select label="Status" value={String(r.status)} onChange={(v) => setR({ ...r, status: Number(v) as Redirect["status"] })} options={REDIRECT_STATUSES.map((s) => ({ value: String(s), label: STATUS_LABEL[s]! }))} className="w-64 justify-between" /></Field>
        <div className="flex items-center justify-between"><span>Case sensitive</span><Switch label="Case sensitive" checked={r.case_sensitive} onChange={(v) => setR({ ...r, case_sensitive: v })} /></div>
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Sheet>
  );
}

function ImportSheet({ cdn }: { cdn: Cdn }) {
  const m = useRedirectMutations(cdn.org, cdn.se);
  const [text, setText] = useState("");
  const [error, setError] = useState<string>();
  const file = useRef<HTMLInputElement>(null);
  const close = () => cdn.set({ import: undefined });
  const run = async () => {
    const parsed = parseRedirectCsv(text);
    if ("error" in parsed) return setError(parsed.error);
    try {
      const r = await m.import.mutateAsync(parsed.items);
      toast.success(`Imported ${r.added} redirect${r.added === 1 ? "" : "s"}${r.skipped ? `, skipped ${r.skipped} already there` : ""}`);
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not import");
    }
  };
  return (
    <Sheet open onOpenChange={(o) => !o && close()} title="Import Redirects" description="One redirect per line: source,destination,status,case_sensitive. Status and case_sensitive are optional." footer={<><Button variant="secondary" onClick={close}>Cancel</Button><Button variant="primary" disabled={m.import.isPending} onClick={() => void run()}>Import</Button></>}>
      <div className="grid gap-3 py-2">
        <textarea aria-label="Redirects (CSV)" rows={10} value={text} onChange={(e) => { setText(e.target.value); setError(undefined); }} placeholder={"/old,/new,308\n/blog/:slug,/articles/:slug,301"} className="w-full rounded-md bg-surface p-3 font-mono shadow-[0_0_0_1px_var(--ds-alpha-400)] outline-none focus:shadow-[0_0_0_2px_var(--ds-blue-700)]" />
        <div className="flex items-center gap-3">
          <Button variant="secondary" onClick={() => file.current?.click()}><Upload strokeWidth={1.5} /> Choose a CSV file</Button>
          <input ref={file} type="file" accept=".csv,text/csv" aria-label="Redirects file" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) void f.text().then((t) => { setText(t); setError(undefined); }); e.target.value = ""; }} />
        </div>
        {error && <p role="alert" className="text-red">{error}</p>}
      </div>
    </Sheet>
  );
}

export function CdnRedirects() {
  const cdn = useCdn();
  const q = useRedirects(cdn.org, cdn.se);
  const m = useRedirectMutations(cdn.org, cdn.se);
  const [del, setDel] = useState<Redirect>();
  const list = q.data?.items ?? [];
  const limit = q.data?.limit ?? cdn.limits?.redirects ?? 0;
  const locked = q.isSuccess && limit === 0;
  const full = !q.isSuccess || (!locked && list.length >= limit);
  const param = typeof cdn.search.redirect === "string" ? cdn.search.redirect : undefined;
  const importing = cdn.search.import === "1" || cdn.search.import === 1;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader
        title="Redirects"
        description="Redirects configured here are available instantly, without a new deployment."
        actions={
          <>
            <Button variant="secondary" disabled={!cdn.canEdit || locked || full} onClick={() => cdn.set({ import: "1" })}><Upload strokeWidth={1.5} /> Import CSV</Button>
            <Button variant="primary" disabled={!cdn.canEdit || locked || full} onClick={() => cdn.set({ redirect: "new" })}><Plus strokeWidth={1.5} /> Add Redirect</Button>
          </>
        }
      />
      {locked && <div className="mb-4"><UpsellBanner><b>Upgrade to Pro to add redirects.</b> <span className="text-muted">Your plan does not include them.</span></UpsellBanner></div>}
      <DataTable query={q} what="redirects"
        rows={list}
        getKey={(r) => r.id}
        loading={q.isLoading}
        empty={<EmptyState icon={<CornerDownRight strokeWidth={1.5} />} title="No redirects yet">Add a redirect to send one path to another.</EmptyState>}
        columns={[
          { id: "source", header: "Source", sort: (r) => r.source, cell: (r) => <span className="font-mono">{r.source}</span> },
          { id: "destination", header: "Destination", cell: (r) => <span className="font-mono">{r.destination}</span> },
          { id: "status", header: "Status", sort: (r) => r.status, cell: (r) => <Pill>{r.status}</Pill> },
          { id: "case", header: "Case-sensitive", cell: (r) => <span className="text-muted">{r.case_sensitive ? "Yes" : "No"}</span> },
          {
            id: "menu",
            header: "",
            className: "w-12",
            cell: (r) => (
              <Menu>
                <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${r.source}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  <MenuItem disabled={!cdn.canEdit} onSelect={() => cdn.set({ redirect: r.id })}>Edit</MenuItem>
                  <MenuItem disabled={!cdn.canEdit} className="text-red" onSelect={() => setDel(r)}>Delete</MenuItem>
                </MenuContent>
              </Menu>
            ),
          },
        ]}
      />
      {!locked && q.isSuccess && <p className="mt-2 text-[13px] text-muted">Redirects usage: {list.length} of {limit}</p>}
      {param && q.isSuccess && <RedirectSheet key={param} cdn={cdn} id={param} list={list} />}
      {importing && <ImportSheet cdn={cdn} />}
      <ConfirmDialog open={!!del} onOpenChange={(o) => !o && setDel(undefined)} title="Delete redirect?" description={del ? `${del.source} will stop redirecting.` : undefined} confirmLabel="Delete" tone="danger" onConfirm={() => m.remove.mutateAsync(del!.id).then(() => toast.success("Redirect deleted"))} />
    </div>
  );
}
