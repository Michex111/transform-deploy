import { useState } from "react";
import { ApiError } from "@/api/client";
import { useDomainMutations } from "@/api/org";
import type { Domain } from "@/api/types";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { ProjectField, ServiceField, useScope } from "./scope";

const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const msg = (e: unknown, fallback: string) => (e instanceof ApiError ? (e.detail ?? e.title) : fallback);

function DnsRow({ type, name, value }: { type: string; name: string; value: string }) {
  return (
    <tr className="border-b border-line last:border-0">
      <td className="h-12 px-3 font-medium">{type}</td>
      <td className="px-3 font-mono text-[13px]"><span className="inline-flex items-center gap-1">{name}<CopyButton value={name} label={`Copy ${type} name`} /></span></td>
      <td className="px-3 font-mono text-[13px]"><span className="inline-flex items-center gap-1 break-all">{value}<CopyButton value={value} label={`Copy ${type} value`} /></span></td>
    </tr>
  );
}

/** Claim a hostname for a service, then show the DNS records to add and check them. */
export function DomainSheet({ org, initial, onClose, existing, scoped }: { org: string; initial: { projectId?: string; se?: string }; onClose: () => void; /** A claimed hostname to verify: opens on its DNS records. */ existing?: Domain; scoped?: boolean }) {
  const scope = useScope(org, initial);
  const { create, verify } = useDomainMutations(org, scope.seId);
  const [hostname, setHostname] = useState("");
  const [domain, setDomain] = useState<Domain | undefined>(existing);
  const [error, setError] = useState<string>();
  const host = hostname.trim().toLowerCase();
  const valid = HOST.test(host);

  async function claim() {
    setError(undefined);
    try {
      setDomain(await create.mutateAsync(host));
    } catch (e) {
      setError(msg(e, "Couldn't add this domain."));
    }
  }
  async function check() {
    setError(undefined);
    try {
      const d = await verify.mutateAsync(domain!.id);
      setDomain(d);
      toast.success(`${d.hostname} is verified`);
      onClose();
    } catch (e) {
      setError(msg(e, "Couldn't verify this domain."));
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={domain ? `Verify ${domain.hostname}` : "Add Domain"}
      description={domain ? "Add these DNS records at your DNS provider, then check them." : "Serve a service on a hostname of your own."}
      footer={domain ? (
        <><Button variant="secondary" onClick={onClose}>Verify later</Button><Button variant="primary" disabled={verify.isPending} onClick={() => void check()}>{verify.isPending ? "Checking…" : "Verify"}</Button></>
      ) : (
        <><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!valid || !scope.seId || create.isPending} onClick={() => void claim()}>{create.isPending ? "Adding…" : "Add Domain"}</Button></>
      )}>
      <div className="space-y-5 pb-4">
        {domain ? (
          <>
            <div className="overflow-hidden rounded-md bg-surface shadow-card">
              <table className="w-full text-left"><thead><tr className="border-b border-line text-muted"><th className="h-10 px-3 font-normal">Type</th><th className="px-3 font-normal">Name</th><th className="px-3 font-normal">Value</th></tr></thead>
                <tbody>
                  {domain.dns && <DnsRow type="TXT" name={domain.dns.txt_name} value={domain.dns.txt_value} />}
                  {domain.dns && <DnsRow type="CNAME" name={domain.hostname} value={domain.dns.cname_target} />}
                </tbody>
              </table>
            </div>
            <p className="text-muted">The hostname serves nothing until the TXT record is found. DNS changes can take a few minutes to spread.</p>
          </>
        ) : (
          <>
            {!scoped && <ProjectField scope={scope} />}
            {!scoped && <ServiceField scope={scope} />}
            <Field label="Domain" hint={hostname && !valid ? "Enter a full domain name such as app.example.com." : "A name you control, e.g. app.example.com."}>
              <Input aria-label="Domain" className="font-mono" placeholder="app.example.com" value={hostname} onChange={(e) => setHostname(e.target.value)} autoFocus />
            </Field>
          </>
        )}
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}
