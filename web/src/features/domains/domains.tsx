import { useQueries } from "@tanstack/react-query";
import { get } from "@/api/client";
import { useRedirectDomain } from "@/api/env";
import { Modal } from "@/components/ui/dialog";
import { Select } from "@/components/ui/select";
import { toastError } from "@/lib/toast-error";
import { LoadErrorCard } from "@/components/app/load-error";
import { copyToast } from "@/lib/copy";
import { useParams } from "@tanstack/react-router";
import { CheckCircle2, Clock, Copy, CornerDownRight, Undo2, Ellipsis, ExternalLink, Globe, KeyRound, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
import { useState } from "react";
import { ApiError } from "@/api/client";
import { useDomainMutations, useDomains } from "@/api/org";
import type { Domain } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { DomainSheet } from "@/features/create/domain-sheet";
import { when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const problem = (e: unknown, fallback: string) => (e instanceof ApiError ? (e.detail ?? e.title) : fallback);

/** The hostnames a service is served on: the platform's own name, and names of your own (which must be verified by DNS). */
export function DomainsPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected, all: envs } = useSelectedServiceEnv(org, projectId, se);
  const q = useDomains(org, selected?.id);
  const { verify, remove } = useDomainMutations(org, selected?.id);
  const redirect = useRedirectDomain(org);
  // The same service's other environments, to see all of its hostnames at once.
  const siblings = envs.filter((e) => e.service_id === selected?.service_id && e.id !== selected?.id);
  const [scope, setScope] = useState<"here" | "all">("here");
  const [status, setStatus] = useState<"all" | "verified" | "waiting">("all");
  const others = useQueries({
    queries: (scope === "all" ? siblings : []).map((e) => ({ queryKey: ["domains", org, e.id], queryFn: () => get<{ items: Domain[] }>(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${e.id}/domains`).then((r) => r.items) })),
  });
  const [redirecting, setRedirecting] = useState<Domain>();
  const [target, setTarget] = useState("");
  const [failures, setFailures] = useState<Record<string, string>>({});
  const admin = atLeast(useRole(org), "admin");
  const [search, setSearch] = useState("");
  const [sheet, setSheet] = useState<{ existing?: Domain } | null>(null);
  const [removing, setRemoving] = useState<Domain | null>(null);
  const [checking, setChecking] = useState<string>();

  const here = (q.data ?? []).map((d) => ({ ...d, env: selected?.environment_name ?? "", own: true }));
  const elsewhere = scope === "all" ? siblings.flatMap((e, i) => (others[i]?.data ?? []).map((d) => ({ ...d, env: e.environment_name, own: false }))) : [];
  const all = [...here, ...elsewhere];
  const shown = all.filter((d) => d.hostname.includes(search.trim().toLowerCase()) && (status === "all" || (status === "verified") === d.verified));
  const targets = (from: Domain) => (q.data ?? []).filter((d) => d.id !== from.id && d.verified && !d.redirect_to);

  function check(d: Domain) {
    setChecking(d.id);
    setFailures(({ [d.id]: _, ...rest }) => rest);
    verify.mutate(d.id, {
      onSuccess: (v) => toast.success(`${v.hostname} is verified`),
      // Kept under the row, where the records it is about are.
      onError: (e) => setFailures((f) => ({ ...f, [d.id]: problem(e, "Couldn't verify this domain.") })),
      onSettled: () => setChecking(undefined),
    });
  }

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Domains" description="The hostnames this service answers on." actions={admin && <Button variant="primary" onClick={() => setSheet({})}><Plus strokeWidth={1.5} /> Add Domain</Button>} />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input aria-label="Search domains" placeholder="Search any domain" value={search} onChange={(e) => setSearch(e.target.value)} left={<Search className="size-4 text-muted" strokeWidth={1.5} />} wrapperClassName="min-w-48 flex-1" />
        {siblings.length > 0 && <Select label="Environment" value={scope} onChange={setScope} options={[{ value: "here", label: "This environment" }, { value: "all", label: "All environments" }]} />}
        <Select label="Status" value={status} onChange={setStatus} options={[{ value: "all", label: "Any status" }, { value: "verified", label: "Verified" }, { value: "waiting", label: "Waiting for DNS" }]} />
      </div>
      {q.isLoadingError ? <LoadErrorCard query={q} what="domains" /> : !selected || q.isLoading ? (
        <Skeleton className="h-40" />
      ) : all.length === 0 ? (
        <Card><EmptyState icon={<Globe strokeWidth={1.5} />} title="No domains" action={admin ? <Button onClick={() => setSheet({})}>Add Domain</Button> : undefined}>A service gets a name of its own once it is deployed. Add your own domain to serve it there too.</EmptyState></Card>
      ) : shown.length === 0 ? (
        <Card><EmptyState icon={<Search strokeWidth={1.5} />} title="No domains match">Try another name or status.</EmptyState></Card>
      ) : (
        <Card>
          <ul aria-label="Domains">
            {shown.map((d) => (
              <li key={d.id} className="flex min-h-14 flex-wrap items-center gap-3 border-b border-line px-4 py-2 last:border-0">
                {d.verified ? <CheckCircle2 aria-label="Verified" role="img" className="size-4 shrink-0 text-teal" strokeWidth={1.5} /> : <Clock aria-label="Waiting for DNS" role="img" className="size-4 shrink-0 text-amber" strokeWidth={1.5} />}
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate font-medium">{d.hostname}</span>
                    <Pill>{d.kind === "platform" ? "Platform" : "Custom"}</Pill>
                    {scope === "all" && <Pill className="capitalize">{d.env}</Pill>}
                  </div>
                  <div className="text-muted">
                    {d.redirect_to ? `Redirects to ${d.redirect_to}` : d.verified ? (d.verified_at ? `Verified ${when(d.verified_at)}` : `Added ${when(d.created_at)}`) : `Waiting for the DNS records · added ${when(d.created_at)}`}
                  </div>
                </div>
                {d.verified && d.url && (
                  <Tooltip content="Visit">
                    <a href={d.url} target="_blank" rel="noreferrer" aria-label={`Visit ${d.hostname}`} className="flex size-8 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"><ExternalLink className="size-4" strokeWidth={1.5} /></a>
                  </Tooltip>
                )}
                {!d.verified && admin && d.own && (
                  <Tooltip content="Check the DNS records">
                    <Button variant="ghost" size="icon" aria-label={`Verify ${d.hostname}`} disabled={checking === d.id} onClick={() => check(d)}><RefreshCw strokeWidth={1.5} className={checking === d.id ? "animate-spin" : undefined} /></Button>
                  </Tooltip>
                )}
                <Menu>
                  <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${d.hostname}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
                  <MenuContent>
                    <MenuItem onSelect={() => void copyToast(d.hostname, "Copied the hostname")}><Copy strokeWidth={1.5} /> Copy Hostname</MenuItem>
                    {!d.verified && d.dns && d.own && <MenuItem onSelect={() => setSheet({ existing: d })}><KeyRound strokeWidth={1.5} /> DNS Records</MenuItem>}
                    {admin && d.own && d.verified && !d.redirect_to && targets(d).length > 0 && <MenuItem onSelect={() => { setTarget(targets(d)[0]!.hostname); setRedirecting(d); }}><CornerDownRight strokeWidth={1.5} /> Redirect to…</MenuItem>}
                    {admin && d.own && d.redirect_to && <MenuItem onSelect={() => redirect.mutate({ id: d.id, to: null }, { onSuccess: () => toast.success(`${d.hostname} serves the service again`), onError: toastError })}><Undo2 strokeWidth={1.5} /> Stop redirecting</MenuItem>}
                    {d.kind === "custom" && admin && d.own && <MenuSeparator />}
                    {d.kind === "custom" && admin && d.own && <MenuItem onSelect={() => setRemoving(d)} className="text-red"><Trash2 strokeWidth={1.5} /> Remove</MenuItem>}
                  </MenuContent>
                </Menu>
                {failures[d.id] && (
                  <div role="alert" className="w-full rounded-md bg-red/10 p-3 text-red">
                    <p>{failures[d.id]}</p>
                    {d.dns && <p className="mt-1 break-all font-mono text-[13px]">TXT {d.dns.txt_name} = {d.dns.txt_value}<br />CNAME {d.hostname} → {d.dns.cname_target}</p>}
                  </div>
                )}
              </li>
            ))}
          </ul>
        </Card>
      )}
      <Modal open={!!redirecting} onOpenChange={(o) => !o && setRedirecting(undefined)} title={`Redirect ${redirecting?.hostname ?? ""}`} description="Every request to it is sent, with its path, to the hostname you choose (308)."
        footer={<>
          <Button variant="secondary" onClick={() => setRedirecting(undefined)}>Cancel</Button>
          <Button variant="primary" disabled={!target || redirect.isPending} onClick={() => redirect.mutate({ id: redirecting!.id, to: target }, { onSuccess: () => { toast.success(`${redirecting!.hostname} now redirects to ${target}`); setRedirecting(undefined); }, onError: toastError })}>Redirect</Button>
        </>}>
        {redirecting && <Select label="Redirect target" value={target} onChange={setTarget} options={targets(redirecting).map((d) => ({ value: d.hostname, label: d.hostname }))} className="w-full justify-between" />}
      </Modal>
      {sheet && selected && <DomainSheet org={org} scoped initial={{ projectId, se }} existing={sheet.existing} onClose={() => setSheet(null)} />}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        tone="danger"
        title={`Remove ${removing?.hostname ?? ""}?`}
        description="The service stops answering on this name. You can add it again later."
        confirmLabel="Remove"
        onConfirm={() => remove.mutateAsync(removing!.id).then(() => void toast.success(`Removed ${removing!.hostname}`))}
      />
    </div>
  );
}
