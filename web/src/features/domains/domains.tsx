import { useParams } from "@tanstack/react-router";
import { CheckCircle2, Clock, Copy, Ellipsis, ExternalLink, Globe, KeyRound, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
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
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const q = useDomains(org, selected?.id);
  const { verify, remove } = useDomainMutations(org, selected?.id);
  const admin = atLeast(useRole(org), "admin");
  const [search, setSearch] = useState("");
  const [sheet, setSheet] = useState<{ existing?: Domain } | null>(null);
  const [removing, setRemoving] = useState<Domain | null>(null);
  const [checking, setChecking] = useState<string>();

  const all = q.data ?? [];
  const shown = all.filter((d) => d.hostname.includes(search.trim().toLowerCase()));

  function check(d: Domain) {
    setChecking(d.id);
    verify.mutate(d.id, {
      onSuccess: (v) => toast.success(`${v.hostname} is verified`),
      onError: (e) => toast.error(problem(e, "Couldn't verify this domain."), { description: "DNS changes can take a few minutes to spread." }),
      onSettled: () => setChecking(undefined),
    });
  }

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Domains" description="The hostnames this service answers on." actions={admin && <Button onClick={() => setSheet({})}><Plus strokeWidth={1.5} /> Add Domain</Button>} />
      <div className="mb-4">
        <Input aria-label="Search domains" placeholder="Search any domain" value={search} onChange={(e) => setSearch(e.target.value)} left={<Search className="size-4 text-muted" strokeWidth={1.5} />} />
      </div>
      {!selected || q.isLoading ? (
        <Skeleton className="h-40" />
      ) : all.length === 0 ? (
        <Card><EmptyState icon={<Globe strokeWidth={1.5} />} title="No domains" action={admin ? <Button onClick={() => setSheet({})}>Add Domain</Button> : undefined}>A service gets a name of its own once it is deployed. Add your own domain to serve it there too.</EmptyState></Card>
      ) : shown.length === 0 ? (
        <Card><EmptyState icon={<Search strokeWidth={1.5} />} title="No domains match">Try another name.</EmptyState></Card>
      ) : (
        <Card>
          <ul aria-label="Domains">
            {shown.map((d) => (
              <li key={d.id} className="flex min-h-14 items-center gap-3 border-b border-line px-4 py-2 last:border-0">
                {d.verified ? <CheckCircle2 aria-label="Verified" role="img" className="size-4 shrink-0 text-teal" strokeWidth={1.5} /> : <Clock aria-label="Waiting for DNS" role="img" className="size-4 shrink-0 text-amber" strokeWidth={1.5} />}
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate font-medium">{d.hostname}</span>
                    <Pill>{d.kind === "platform" ? "Platform" : "Custom"}</Pill>
                  </div>
                  <div className="text-muted">
                    {d.verified ? (d.verified_at ? `Verified ${when(d.verified_at)}` : `Added ${when(d.created_at)}`) : `Waiting for the DNS records · added ${when(d.created_at)}`}
                  </div>
                </div>
                {d.verified && d.url && (
                  <Tooltip content="Visit">
                    <a href={d.url} target="_blank" rel="noreferrer" aria-label={`Visit ${d.hostname}`} className="flex size-8 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg"><ExternalLink className="size-4" strokeWidth={1.5} /></a>
                  </Tooltip>
                )}
                {!d.verified && admin && (
                  <Tooltip content="Check the DNS records">
                    <Button variant="ghost" size="icon" aria-label={`Verify ${d.hostname}`} disabled={checking === d.id} onClick={() => check(d)}><RefreshCw strokeWidth={1.5} className={checking === d.id ? "animate-spin" : undefined} /></Button>
                  </Tooltip>
                )}
                <Menu>
                  <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${d.hostname}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
                  <MenuContent>
                    <MenuItem onSelect={() => void navigator.clipboard?.writeText(d.hostname).then(() => toast.success("Copied the hostname"))}><Copy strokeWidth={1.5} /> Copy Hostname</MenuItem>
                    {!d.verified && d.dns && <MenuItem onSelect={() => setSheet({ existing: d })}><KeyRound strokeWidth={1.5} /> DNS Records</MenuItem>}
                    {d.kind === "custom" && admin && <MenuSeparator />}
                    {d.kind === "custom" && admin && <MenuItem onSelect={() => setRemoving(d)} className="text-red"><Trash2 strokeWidth={1.5} /> Remove</MenuItem>}
                  </MenuContent>
                </Menu>
              </li>
            ))}
          </ul>
        </Card>
      )}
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
