import { toastError } from "@/lib/toast-error";
import { ApiError } from "@/api/client";
import { LoadError, LoadErrorCard } from "@/components/app/load-error";
import { useParams, useRouter } from "@tanstack/react-router";
import { BookOpen, ChevronLeft, MoreHorizontal, Plus } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { toast } from "sonner";
import { useNotebook, useNotebookMutations, useNotebooks, useObsQuery } from "@/api/observability";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/dialog";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";
import { describeQuery, filterToText, type Notebook } from "@/lib/observability";
import { QueryResultView } from "./query";
import { ObsToolbar, useObsScope } from "./shared";

const base = (org: string, projectId?: string, se?: string) => (projectId && se ? paths.serviceArea(org, projectId, se, "observability", "notebooks") : paths.orgArea(org, "observability", "notebooks"));

/** A one-field dialog (new notebook, rename). */
function NameDialog({ open, onOpenChange, title, initial = "", action, onSubmit }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; initial?: string; action: string; onSubmit: (name: string) => void | Promise<unknown> }) {
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (open) setName(initial); }, [open, initial]);
  const formId = useId();
  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      className="w-[min(440px,calc(100vw-32px))]"
      footer={
        <>
          <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" disabled={!name.trim() || busy}>{action}</Button>
        </>
      }
    >
      <form id={formId} onSubmit={async (e) => { e.preventDefault(); setBusy(true); try { await onSubmit(name.trim()); onOpenChange(false); } catch { /* the failed mutation has already said why */ } finally { setBusy(false); } }}>
        <Field label="Name"><Input aria-label="Notebook name" placeholder="Checkout latency" autoFocus value={name} onChange={(e) => setName(e.target.value)} maxLength={64} /></Field>
      </form>
    </Modal>
  );
}

export function NotebooksPage() {
  const s = useObsScope();
  const router = useRouter();
  const q = useNotebooks(s.org);
  const m = useNotebookMutations(s.org);
  const [creating, setCreating] = useState(false);
  const [renaming, setRenaming] = useState<Notebook>();
  const [deleting, setDeleting] = useState<Notebook>();
  const none = !!s.limits && s.limits.notebooks === 0;
  const items = q.data ?? [];
  const create = (
    <Button variant="primary" disabled={none} onClick={() => setCreating(true)}><Plus strokeWidth={1.5} /> New Notebook</Button>
  );
  return (
    <div className="mx-auto max-w-6xl p-6">
      <PageHeader title="Notebooks" description="Store queries and share them with your team members." actions={create} />
      {!q.isLoading && !q.isLoadingError && items.length === 0 ? (
        <div className="rounded-md bg-surface shadow-card">
          <EmptyState icon={<BookOpen strokeWidth={1.5} />} title="Observability Notebooks" action={create}>
            {none ? "Notebooks are part of Observability Plus." : "Store queries and share them with your team members."}
          </EmptyState>
        </div>
      ) : (
        <DataTable query={q} what="notebooks"
          rows={items}
          getKey={(n) => n.id}
          loading={q.isLoading}
          columns={[
            { id: "name", header: "Name", cell: (n) => <NavLink href={`${base(s.org, s.projectId, s.se)}/${n.id}`} className="font-medium hover:underline">{n.name}</NavLink>, sort: (n) => n.name },
            { id: "cells", header: "Queries", cell: (n) => <span className="num">{n.cells.length}</span>, sort: (n) => n.cells.length },
            { id: "by", header: "Created by", cell: (n) => n.created_by, sort: (n) => n.created_by },
            { id: "updated", header: "Updated", cell: (n) => <span className="text-muted">{when(n.updated_at)}</span>, sort: (n) => n.updated_at },
            {
              id: "menu",
              header: "",
              className: "w-12",
              cell: (n) => (
                <Menu>
                  <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${n.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                  <MenuContent>
                    <MenuItem onSelect={() => setRenaming(n)}>Rename</MenuItem>
                    <MenuItem className="text-red" onSelect={() => setDeleting(n)}>Delete</MenuItem>
                  </MenuContent>
                </Menu>
              ),
            },
          ]}
        />
      )}
      <NameDialog open={creating} onOpenChange={setCreating} title="New Notebook" action="Create" onSubmit={async (name) => { const n = await m.create.mutateAsync({ name }).catch((e: Error) => { toast.error(e.message); throw e; }); void router.history.push(`${base(s.org, s.projectId, s.se)}/${n.id}`); }} />
      <NameDialog open={!!renaming} onOpenChange={(o) => !o && setRenaming(undefined)} title="Rename Notebook" initial={renaming?.name} action="Save" onSubmit={(name) => m.update.mutateAsync({ id: renaming!.id, name }).catch((e: unknown) => { toastError(e); throw e; })} />
      <ConfirmDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(undefined)} title="Delete notebook?" description={`“${deleting?.name}” and its queries will be deleted. This cannot be undone.`} confirmLabel="Delete" tone="danger" onConfirm={() => m.remove.mutateAsync(deleting!.id)} />
    </div>
  );
}

function Cell({ nb, i }: { nb: Notebook; i: number }) {
  const s = useObsScope();
  const router = useRouter();
  const m = useNotebookMutations(s.org);
  const c = nb.cells[i]!;
  const q = useObsQuery(s.org, c.query, s.range);
  const open = () => {
    const p = new URLSearchParams({ metric: c.query.metric, agg: c.query.agg, by: c.query.by.join(",") });
    const f = filterToText(c.query.filter);
    if (f) p.set("f", f);
    const dest = s.scope === "service" ? paths.serviceArea(s.org, s.projectId!, s.se!, "observability", "query") : paths.orgArea(s.org, "observability", "query");
    void router.history.push(`${dest}?${p}`);
  };
  return (
    <Card role="region" aria-label={c.title}>
      <CardHeader>
        <div className="min-w-0">
          <CardTitle>{c.title}</CardTitle>
          <p className="mt-0.5 truncate text-[13px] text-muted">{describeQuery(c.query)}</p>
        </div>
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${c.title}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
          <MenuContent>
            <MenuItem onSelect={open}>Open in Query</MenuItem>
            <MenuItem className="text-red" onSelect={() => m.update.mutate({ id: nb.id, cells: nb.cells.filter((_, j) => j !== i) }, { onError: toastError })}>Remove from notebook</MenuItem>
          </MenuContent>
        </Menu>
      </CardHeader>
      <div className="p-4 pt-0">{q.isLoadingError ? <LoadError query={q} what="this query" /> : <QueryResultView r={q.data} view="line" loading={q.isLoading} unitMetric={c.query.metric} />}</div>
    </Card>
  );
}

export function NotebookPage() {
  const s = useObsScope();
  const { id } = useParams({ strict: false }) as { id?: string };
  const router = useRouter();
  const q = useNotebook(s.org, id);
  const m = useNotebookMutations(s.org);
  const [renaming, setRenaming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const nb = q.data;
  return (
    <div className="mx-auto max-w-6xl p-6">
      <NavLink href={base(s.org, s.projectId, s.se)} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-fg"><ChevronLeft className="size-4" strokeWidth={1.5} /> Notebooks</NavLink>
      {q.isLoadingError && !(q.error instanceof ApiError && q.error.status === 404) ? (
        <LoadErrorCard query={q} what="this notebook" />
      ) : q.isError ? (
        <div className="rounded-md bg-surface shadow-card"><EmptyState icon={<BookOpen strokeWidth={1.5} />} title="No such notebook">It may have been deleted.</EmptyState></div>
      ) : (
        <>
          <PageHeader
            title={nb?.name ?? "…"}
            description={nb ? `${nb.cells.length} ${nb.cells.length === 1 ? "query" : "queries"} · by ${nb.created_by}` : undefined}
            actions={
              <Menu>
                <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="Notebook actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  <MenuItem onSelect={() => setRenaming(true)}>Rename</MenuItem>
                  <MenuItem className="text-red" onSelect={() => setDeleting(true)}>Delete</MenuItem>
                </MenuContent>
              </Menu>
            }
          />
          <ObsToolbar s={s} />
          {nb && nb.cells.length === 0 ? (
            <div className="rounded-md bg-surface shadow-card"><EmptyState icon={<BookOpen strokeWidth={1.5} />} title="No queries yet">Run a query and choose Add to Notebook to keep it here.</EmptyState></div>
          ) : (
            <div className="grid gap-4">{nb?.cells.map((c, i) => <Cell key={c.id} nb={nb} i={i} />)}</div>
          )}
          {nb && <NameDialog open={renaming} onOpenChange={setRenaming} title="Rename Notebook" initial={nb.name} action="Save" onSubmit={(name) => m.update.mutateAsync({ id: nb.id, name }).catch((e: unknown) => { toastError(e); throw e; })} />}
          {nb && <ConfirmDialog open={deleting} onOpenChange={setDeleting} title="Delete notebook?" description={`“${nb.name}” and its queries will be deleted. This cannot be undone.`} confirmLabel="Delete" tone="danger" onConfirm={async () => { await m.remove.mutateAsync(nb.id); void router.history.push(base(s.org, s.projectId, s.se)); }} />}
        </>
      )}
    </div>
  );
}
