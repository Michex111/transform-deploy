import { NavLink } from "@/components/app/nav-link";
import { Select } from "@/components/ui/select";
import { paths } from "@/lib/paths";
import { ImportEnvSheet } from "./import-sheet";
import { SecretWarnings } from "./warnings";
import { LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { useParams } from "@tanstack/react-router";
import { AlertTriangle, Braces, Copy, Ellipsis, Eye, EyeOff, Lock, Pencil, Plus, Search, Trash2 } from "lucide-react";
import { useState } from "react";
import { ApiError } from "@/api/client";
import { useEnv, useSetEnv } from "@/api/org";
import { useCreateDeployment } from "@/api/service";
import type { EnvVar } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { EnvSheet } from "@/features/create/env-sheet";
import { when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

type Filter = "all" | "secret" | "config";
const problem = (e: unknown, fallback: string) => (e instanceof ApiError ? (e.detail ?? e.title) : fallback);

function Row({ v, canEdit, onEdit, onRemove }: { v: EnvVar; canEdit: boolean; onEdit: () => void; onRemove: () => void }) {
  const [shown, setShown] = useState(false);
  return (
    <li className="flex min-h-14 items-center gap-3 border-b border-line px-4 py-2 last:border-0">
      <Braces className="size-4 shrink-0 text-muted" strokeWidth={1.5} aria-hidden />
      <span className="min-w-0 flex-1 truncate font-mono text-[13px] font-medium sm:w-56 sm:flex-none" title={v.key}>{v.key}</span>
      <span className="shrink-0 sm:w-20">{v.secret && <Pill className="gap-1"><Lock className="size-3" strokeWidth={1.5} aria-hidden />Secret</Pill>}</span>
      <span className="hidden min-w-0 flex-1 truncate font-mono text-[13px] text-muted sm:block" data-testid={`value-${v.key}`}>
        {v.secret || !shown ? "••••••••••" : v.value}
      </span>
      {!v.secret && (
        <Button variant="ghost" size="icon" aria-label={shown ? `Hide ${v.key}` : `Show ${v.key}`} onClick={() => setShown(!shown)}>
          {shown ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}
        </Button>
      )}
      <span className="hidden shrink-0 text-right text-muted sm:block">Updated {when(v.updated_at)}{v.updated_by ? ` by ${v.updated_by}` : ""}</span>
      <Menu>
        <MenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label={`Actions for ${v.key}`}><Ellipsis strokeWidth={1.5} /></Button>
        </MenuTrigger>
        <MenuContent>
          {canEdit && <MenuItem onSelect={onEdit}><Pencil strokeWidth={1.5} /> Edit</MenuItem>}
          <MenuItem onSelect={() => void copyToast(v.key, "Copied the name")}><Copy strokeWidth={1.5} /> Copy Name</MenuItem>
          {canEdit && <MenuSeparator />}
          {canEdit && <MenuItem onSelect={onRemove} className="text-red"><Trash2 strokeWidth={1.5} /> Remove</MenuItem>}
        </MenuContent>
      </Menu>
    </li>
  );
}

/** The service's environment variables: search, filter by type, add, edit, remove. Secrets are never shown. */
export function EnvPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const q = useEnv(org, selected?.id);
  const save = useSetEnv(org, selected?.id);
  const redeploy = useCreateDeployment(org, selected?.id);
  const canEdit = atLeast(useRole(org), "developer");
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [sheet, setSheet] = useState<{ edit?: EnvVar } | null>(null);
  const [removing, setRemoving] = useState<EnvVar | null>(null);
  const [importing, setImporting] = useState(false);
  const [order, setOrder] = useState<"name" | "updated">("name");

  const vars = q.data?.vars ?? [];
  const shown = vars
    .filter((v) => (filter === "all" ? true : filter === "secret" ? v.secret : !v.secret))
    .filter((v) => v.key.toLowerCase().includes(search.trim().toLowerCase()))
    .sort((a, b) => (order === "name" ? a.key.localeCompare(b.key) : b.updated_at.localeCompare(a.updated_at)));
  const stale = !!q.data && q.data.deployed_version != null && q.data.deployed_version < q.data.version;

  const isStatic = selected?.service_type === "static";

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader
        title="Environment Variables"
        description={isStatic ? "A static site is built from its repository and served as files, so variables set here do not reach it." : "Passed to the service as it starts. Changing them restarts a running service with the new values."}
        actions={canEdit && !isStatic && (
          <>
            <Button variant="secondary" disabled={!selected || q.isLoading} onClick={() => setImporting(true)}>Import .env</Button>
            <Button variant="primary" onClick={() => setSheet({})}><Plus strokeWidth={1.5} /> Add</Button>
          </>
        )}
      />
      {selected && <SecretWarnings org={org} projectId={projectId} service={selected.service_name} />}
      {stale && (
        <div role="status" className="mb-4 flex items-center gap-3 rounded-md bg-amber/10 px-4 py-3 text-amber">
          <AlertTriangle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden />
          <span className="flex-1">Changes made after the running deployment started are not applied yet. Redeploy to apply them.</span>
          {canEdit && (
            <Button variant="secondary" disabled={redeploy.isPending} onClick={() => redeploy.mutate({}, { onSuccess: () => toast.success("Redeploying with the current variables"), onError: (e) => toast.error(problem(e, "Couldn't redeploy.")) })}>Redeploy</Button>
          )}
        </div>
      )}
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="min-w-48 flex-1">
          <Input aria-label="Search variables" placeholder="Search by name" value={search} onChange={(e) => setSearch(e.target.value)} left={<Search className="size-4 text-muted" strokeWidth={1.5} />} />
        </div>
        <Select label="Sort by" value={order} onChange={setOrder} options={[{ value: "name", label: "Name" }, { value: "updated", label: "Last updated" }]} />
        <Segmented label="Type" value={filter} onChange={setFilter} options={[{ value: "all", label: "All" }, { value: "secret", label: "Secret" }, { value: "config", label: "Config" }]} />
      </div>
      {q.isLoadingError ? <LoadErrorCard query={q} what="variables" /> : !selected || q.isLoading ? (
        <Skeleton className="h-48" />
      ) : vars.length === 0 ? (
        <Card><EmptyState icon={<Braces strokeWidth={1.5} />} title="No environment variables" action={canEdit ? <Button onClick={() => setSheet({})}>Add Variable</Button> : undefined}>Add the settings and keys your service reads when it starts.</EmptyState></Card>
      ) : shown.length === 0 ? (
        <Card><EmptyState icon={<Search strokeWidth={1.5} />} title="No variables match">Try another name or type.</EmptyState></Card>
      ) : (
        <Card><ul aria-label="Environment variables">{shown.map((v) => <Row key={v.key} v={v} canEdit={canEdit} onEdit={() => setSheet({ edit: v })} onRemove={() => setRemoving(v)} />)}</ul></Card>
      )}
      {!!q.data?.shared?.length && (
        <section aria-label="Shared from the team" className="mt-6">
          <h2 className="mb-2 font-semibold tracking-[var(--tracking-ui)]">Shared from the team</h2>
          <Card>
            <ul>
              {q.data.shared.map((v) => (
                <li key={v.key} className="flex h-11 items-center gap-3 border-b border-line px-4 last:border-0">
                  <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{v.key}</span>
                  {v.secret && <Pill>Secret</Pill>}
                  <NavLink href={paths.sharedEnv(org)} className="text-muted hover:text-fg">Shared Variables</NavLink>
                </li>
              ))}
            </ul>
          </Card>
        </section>
      )}
      {importing && selected && <ImportEnvSheet org={org} se={selected.id} vars={vars} onClose={() => setImporting(false)} />}
      {sheet && selected && <EnvSheet org={org} scoped initial={{ projectId, se }} edit={sheet.edit && { key: sheet.edit.key, secret: sheet.edit.secret, value: sheet.edit.value ?? null }} onClose={() => setSheet(null)} />}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        tone="danger"
        title={`Remove ${removing?.key ?? ""}?`}
        description="A running service restarts without it."
        confirmLabel="Remove"
        onConfirm={() => save.mutateAsync({ unset: [removing!.key] }).then(() => void toast.success(`Removed ${removing!.key}`))}
      />
    </div>
  );
}
