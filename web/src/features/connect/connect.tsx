import { useParams } from "@tanstack/react-router";
import { Plug } from "lucide-react";
import { useState } from "react";
import { useConnect } from "@/api/org";
import { EmptyState } from "@/components/app/empty-state";
import { KV } from "@/components/app/kv";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { CopyButton } from "@/components/ui/copy-button";
import { Skeleton } from "@/components/ui/skeleton";
import { UnderlineTabs } from "@/components/ui/tabs";
import { paths } from "@/lib/paths";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

function Copyable({ value, label }: { value: string; label: string }) {
  return (
    <span className="inline-flex items-center gap-1">
      <span className="font-mono text-[13px]">{value}</span>
      <CopyButton value={value} label={label} />
    </span>
  );
}

/** How to reach the service and work with it: its address, port, the DNS records still to add, and commands to copy. */
export function ConnectPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const q = useConnect(org, selected?.id);
  const d = q.data;
  const [tab, setTab] = useState(0);
  const snippets = d?.snippets ?? [];
  const snip = snippets[Math.min(tab, snippets.length - 1)];
  const pending = (d?.domains ?? []).filter((x) => !x.verified && x.dns);

  return (
    <div className="mx-auto max-w-4xl p-6">
      <PageHeader title="Connect" description="How to reach this service and work with it." />
      {!selected || q.isLoading ? (
        <Skeleton className="h-64" />
      ) : !d ? (
        <Card><EmptyState icon={<Plug strokeWidth={1.5} />} title="Couldn't load this">Try again in a moment.</EmptyState></Card>
      ) : (
        <div className="grid gap-4">
          <Card role="region" aria-label="Address">
            <CardHeader><CardTitle>Address</CardTitle>{!d.deployed && <Pill>Not deployed</Pill>}</CardHeader>
            <div className="grid gap-4 px-4 pb-4 sm:grid-cols-3">
              <KV label="URL">{d.url ? <Copyable value={d.url} label="Copy URL" /> : <span className="font-normal text-muted">Nothing is served yet</span>}</KV>
              <KV label="Port">{d.port != null ? <span className="num">{d.port}</span> : <span className="font-normal text-muted">{d.type === "static" ? "Served from the edge" : "—"}</span>}</KV>
              <KV label="Protocol">{d.protocol ? d.protocol.toUpperCase() : "—"}</KV>
            </div>
          </Card>

          {pending.length > 0 && (
            <Card role="region" aria-label="DNS records to add">
              <CardHeader><CardTitle>DNS records to add</CardTitle></CardHeader>
              <div className="grid gap-4 px-4 pb-4">
                {pending.map((x) => (
                  <div key={x.id}>
                    <div className="mb-1 font-medium">{x.hostname}</div>
                    <table className="w-full text-left">
                      <tbody>
                        <tr className="border-t border-line"><th scope="row" className="h-10 w-20 font-normal text-muted">TXT</th><td><Copyable value={x.dns!.txt_name} label={`Copy TXT name for ${x.hostname}`} /></td><td><Copyable value={x.dns!.txt_value} label={`Copy TXT value for ${x.hostname}`} /></td></tr>
                        <tr className="border-t border-line"><th scope="row" className="h-10 w-20 font-normal text-muted">CNAME</th><td><Copyable value={x.hostname} label={`Copy CNAME name for ${x.hostname}`} /></td><td><Copyable value={x.dns!.cname_target} label={`Copy CNAME target for ${x.hostname}`} /></td></tr>
                      </tbody>
                    </table>
                  </div>
                ))}
                <p className="text-muted">Once the records are in place, verify the domain on the <NavLink href={paths.domains(org, projectId, se)} className="underline">Domains</NavLink> page.</p>
              </div>
            </Card>
          )}

          {d.deploy_hooks && (
            <Card role="region" aria-label="Deploy hooks">
              <CardHeader><CardTitle>Deploy hooks</CardTitle></CardHeader>
              <div className="px-4 pb-4">
                {d.deploy_hooks.length === 0 ? (
                  <p className="text-muted">No deploy hook starts a deploy of this environment yet. Create one in the <NavLink href={paths.projectHooks(org, projectId)} className="underline">project's settings</NavLink>.</p>
                ) : (
                  <ul className="divide-y divide-line">
                    {d.deploy_hooks.map((h) => (
                      <li key={h.id} className="flex items-center gap-3 py-2">
                        <span className="font-medium">{h.name}</span>
                        <span className="font-mono text-[13px] text-muted">{h.hint}</span>
                      </li>
                    ))}
                  </ul>
                )}
                {d.deploy_hook_url && <div className="mt-3 text-muted">A hook is called with <span className="font-mono text-[13px] text-fg">POST {d.deploy_hook_url}</span>. Its token is shown only when it is created.</div>}
              </div>
            </Card>
          )}

          {snip && (
            <Card role="region" aria-label="Commands">
              <CardHeader><CardTitle>Commands</CardTitle></CardHeader>
              <div className="px-4 pb-4">
                <UnderlineTabs label="Commands" value={String(Math.min(tab, snippets.length - 1))} onChange={(v) => setTab(Number(v))} tabs={snippets.map((s, i) => ({ value: String(i), label: s.title.split(" (")[0]!.replace(/^Check the DNS records for .*/, "Check DNS") }))} />
                <div className="mt-4 flex items-start justify-between gap-3 rounded-md bg-[var(--ds-gray-100)] p-3 font-mono text-[13px]">
                  <code className="min-w-0 whitespace-pre-wrap break-all">{snip.command}</code>
                  <CopyButton value={snip.command} label="Copy command" />
                </div>
                {snip.title.includes("(") && <p className="mt-2 text-muted">{snip.title.slice(snip.title.indexOf("(") + 1, -1)}</p>}
              </div>
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
