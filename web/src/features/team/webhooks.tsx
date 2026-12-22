import { MoreHorizontal, Webhook as WebhookIcon } from "lucide-react";
import { useState } from "react";
import { useDeliveries, useWebhookMutations, useWebhooks } from "@/api/billing";
import type { Webhook, WebhookDelivery, WebhookEventKind } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { RevealDialog } from "@/features/storage/credentials";
import { problem } from "@/features/service-settings/frame";
import { when } from "@/lib/format";
import { WEBHOOK_GROUPS, eventLabel } from "@/lib/webhooks";
import { TeamPage } from "./page";

function CreateSheet({ org, onClose, onMade }: { org: string; onClose: () => void; onMade: (secret: string) => void }) {
  const m = useWebhookMutations(org);
  const [url, setUrl] = useState("https://");
  const [events, setEvents] = useState<WebhookEventKind[]>(["deploy.failed"]);
  const [shown, setShown] = useState(false);
  const bad = !/^https:\/\/[^/\s]+/.test(url) ? "Use an https URL, like https://example.com/hooks/transform." : events.length === 0 ? "Choose at least one event." : undefined;
  const run = () => {
    setShown(true);
    if (bad) return;
    m.create.mutate({ url, events }, { onSuccess: (r) => { onClose(); onMade(r.secret); }, onError: (e) => toast.error(problem(e, "Couldn't create it.")) });
  };
  const toggle = (k: WebhookEventKind, on: boolean) => setEvents(on ? [...events, k] : events.filter((e) => e !== k));
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Create Webhook" description="Transform sends a signed POST to this URL when the events you pick happen."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={m.create.isPending} onClick={run}>Create</Button></>}>
      <div className="grid gap-5 pb-4">
        <Field label="Endpoint URL"><Input aria-label="Endpoint URL" className="font-mono" value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
        <div>
          <div className="mb-2 font-medium">Events</div>
          <div className="grid gap-4">
            {WEBHOOK_GROUPS.map((g) => (
              <fieldset key={g.title}>
                <legend className="mb-1 text-[13px] font-medium text-muted">{g.title}</legend>
                {g.events.map((e) => <label key={e.kind} className="flex items-center gap-2 py-0.5"><input type="checkbox" checked={events.includes(e.kind)} onChange={(x) => toggle(e.kind, x.target.checked)} /> {e.label}</label>)}
              </fieldset>
            ))}
          </div>
        </div>
        {shown && bad && <p role="alert" className="text-red">{bad}</p>}
      </div>
    </Sheet>
  );
}

const DeliveryPill = ({ d }: { d: Pick<WebhookDelivery, "ok" | "status"> }) => <Pill className={d.ok ? "text-teal" : "text-red"}>{d.status ?? "No answer"}</Pill>;

function Deliveries({ org, hook, onClose }: { org: string; hook: Webhook; onClose: () => void }) {
  const q = useDeliveries(org, hook.id);
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Deliveries" description={hook.url}>
      <DataTable query={q} what="deliveries"
        rows={q.data ?? []}
        getKey={(d) => d.id}
        loading={q.isLoading}
        empty={<EmptyState icon={<WebhookIcon strokeWidth={1.5} />} title="Nothing sent yet">Send a test to see a delivery here.</EmptyState>}
        columns={[
          { id: "at", header: "When", cell: (d: WebhookDelivery) => when(d.at) },
          { id: "event", header: "Event", cell: (d: WebhookDelivery) => <span className="font-mono text-[13px]">{d.event}</span> },
          { id: "status", header: "Answer", cell: (d: WebhookDelivery) => <DeliveryPill d={d} /> },
          { id: "ms", header: "Time", className: "text-right", cell: (d: WebhookDelivery) => <span className="num">{d.ms} ms</span> },
        ]}
      />
    </Sheet>
  );
}

function Body({ org }: { org: string }) {
  const q = useWebhooks(org);
  const m = useWebhookMutations(org);
  const [creating, setCreating] = useState(false);
  const [secret, setSecret] = useState<string>();
  const [log, setLog] = useState<Webhook>();
  const [drop, setDrop] = useState<Webhook>();
  const test = (h: Webhook) => m.test.mutate(h.id, { onSuccess: (d) => (d.ok ? toast.success(`Delivered: ${d.status}, ${d.ms} ms`) : toast.error(`The endpoint answered ${d.status ?? "nothing"}`)), onError: (e) => toast.error(problem(e, "Couldn't send.")) });
  return (
    <>
      <div className="flex justify-end"><Button variant="primary" onClick={() => setCreating(true)}>Create Webhook</Button></div>
      <DataTable query={q} what="webhooks"
        rows={q.data ?? []}
        getKey={(h) => h.id}
        loading={q.isLoading}
        empty={<EmptyState icon={<WebhookIcon strokeWidth={1.5} />} title="No webhooks">Create one to be told when deployments finish, alerts fire and more.</EmptyState>}
        columns={[
          { id: "url", header: "Endpoint", cell: (h: Webhook) => <span className="font-mono text-[13px]">{h.url}</span> },
          { id: "events", header: "Events", cell: (h: Webhook) => <span title={h.events.map(eventLabel).join(", ")}><Pill>{h.events.length} event{h.events.length === 1 ? "" : "s"}</Pill></span> },
          { id: "last", header: "Last delivery", cell: (h: Webhook) => (h.last_delivery ? <span className="flex items-center gap-2"><DeliveryPill d={h.last_delivery} /><span className="text-muted">{when(h.last_delivery.at)}</span></span> : <span className="text-muted">Never</span>) },
          { id: "on", header: "Enabled", cell: (h: Webhook) => <Switch label={`Enable ${h.url}`} checked={h.enabled} onChange={(enabled) => m.update.mutate({ id: h.id, enabled }, { onError: (e) => toast.error(problem(e, "Couldn't change it.")) })} /> },
          { id: "menu", header: "", className: "w-12", cell: (h: Webhook) => (
            <Menu>
              <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${h.url}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => test(h)}>Send test</MenuItem>
                <MenuItem onSelect={() => setLog(h)}>View deliveries</MenuItem>
                <MenuItem className="text-red" onSelect={() => setDrop(h)}>Delete</MenuItem>
              </MenuContent>
            </Menu>
          ) },
        ]}
      />
      {creating && <CreateSheet org={org} onClose={() => setCreating(false)} onMade={setSecret} />}
      {secret && <RevealDialog title="Webhook created" description="Verify each delivery with this secret: X-Transform-Signature is the HMAC-SHA256 of the body." items={[{ label: "Signing secret", value: secret, secret: true }]} filename="webhook-secret.csv" onDone={() => setSecret(undefined)} />}
      {log && <Deliveries org={org} hook={log} onClose={() => setLog(undefined)} />}
      <ConfirmDialog open={!!drop} onOpenChange={(o) => !o && setDrop(undefined)} tone="danger" title="Delete webhook?" description={drop ? `${drop.url} stops receiving events.` : undefined} confirmLabel="Delete" onConfirm={() => m.remove.mutateAsync(drop!.id).then(() => void toast.success("Webhook deleted"))} />
    </>
  );
}
export function WebhooksPage() {
  return <TeamPage title="Webhooks" description="Signed HTTP callbacks for what happens in this team.">{(c) => <Body org={c.org} />}</TeamPage>;
}
