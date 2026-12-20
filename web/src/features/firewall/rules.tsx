import { ArrowDown, ArrowUp, Info, ListOrdered, MoreHorizontal, Plus, ShieldAlert, Sparkles } from "lucide-react";
import { Dialog } from "radix-ui";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import { ConditionBuilder, ActionBuilder } from "@/components/app/condition-builder";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Tooltip } from "@/components/ui/tooltip";
import { Pill } from "@/components/app/pill";
import { ConfirmDialog } from "@/components/ui/confirm";
import { defaultAction, describeGroups, newCondition, type Groups } from "@/lib/conditions";
import { EXEC_ORDER, FW_ACTIONS, FW_ATTRS, actionLabel, hostError, ipError, isRateLimit, ruleError, type FwRule, type IpEntry } from "@/lib/firewall";
import { FwHeader, AttackModeDialog, useFw, type Fw } from "./shared";

const uid = (p: string) => `${p}-${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
/** Close a dialog that lives in the URL: take its parameters out. */
const closeParams = (fw: Fw, ...keys: string[]) => fw.set(Object.fromEntries(keys.map((k) => [k, undefined])));
const str = (v: unknown) => (v === undefined ? undefined : String(v));

// -- the rule editor -------------------------------------------------------------------------------------------------------
function RuleEditor({ fw, id }: { fw: Fw; id: string }) {
  const existing = id === "new" ? undefined : fw.draft?.rules.find((r) => r.id === id);
  const kind = str(fw.search.kind);
  const attr = str(fw.search.attr);
  const value = str(fw.search.value);
  const fresh = (): FwRule => {
    const c = newCondition(FW_ATTRS.some((a) => a.id === attr) ? attr! : "path");
    return { id: uid("r"), name: "New Rule", description: "", conditions: [[{ ...c, value: value ?? "" }]], action: defaultAction(FW_ACTIONS.find((a) => a.id === (kind === "ratelimit" ? "ratelimit" : "deny"))!), enabled: true };
  };
  const [rule, setRule] = useState<FwRule>(() => existing ?? fresh());
  const [busy, setBusy] = useState(false);
  const [shown, setShown] = useState(false);
  useEffect(() => { if (existing) setRule(existing); }, [existing?.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const error = ruleError(rule);
  const close = () => closeParams(fw, "rule", "kind", "attr", "value");
  const save = async () => {
    setShown(true);
    if (error) return;
    setBusy(true);
    const ok = await fw.stage((c) => ({ ...c, rules: existing ? c.rules.map((r) => (r.id === rule.id ? rule : r)) : [...c.rules, rule] }));
    setBusy(false);
    if (ok) close();
  };
  return (
    <Dialog.Root open onOpenChange={(o) => !o && close()}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className="td-dialog fixed inset-x-3 inset-y-3 z-50 mx-auto flex max-w-3xl flex-col rounded-lg bg-bg shadow-popover outline-none sm:inset-y-6">
          <div className="flex items-start justify-between gap-4 border-b border-line px-6 py-4">
            <div>
              <button onClick={close} className="mb-1 text-muted hover:text-fg">← All Rules</button>
              <Dialog.Title className="text-xl font-semibold tracking-[var(--tracking-ui)]">{existing ? "Edit Rule" : "New Rule"}</Dialog.Title>
              <Dialog.Description className="sr-only">Choose when the rule applies and what it does.</Dialog.Description>
            </div>
            <div className="flex gap-2">
              <Button variant="secondary" onClick={close}>Cancel</Button>
              <Button variant="primary" disabled={busy} onClick={() => void save()}>{existing ? "Save Rule" : "Add Rule"}</Button>
            </div>
          </div>
          <div className="min-h-0 flex-1 overflow-auto px-6 py-5">
            <div className="grid gap-5">
              <div className="flex items-center gap-2 rounded-md bg-surface p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
                <Sparkles className="size-4 text-muted" strokeWidth={1.5} />
                <Input aria-label="Describe the rule" disabled placeholder="Describe what you want to block or allow…" wrapperClassName="flex-1" />
                <Tooltip content="Not available yet"><span><Button variant="secondary" disabled>Generate Rule</Button></span></Tooltip>
              </div>
              <div className="flex items-center gap-3 text-muted"><span className="h-px flex-1 bg-line" />OR<span className="h-px flex-1 bg-line" /></div>
              <Field label="Name"><Input aria-label="Name" value={rule.name} onChange={(e) => setRule({ ...rule, name: e.target.value })} maxLength={64} /></Field>
              <Field label="Description (Optional)"><Input aria-label="Description" value={rule.description} onChange={(e) => setRule({ ...rule, description: e.target.value })} maxLength={200} /></Field>
              <div>
                <div className="mb-2 font-medium">Configure</div>
                <div className="grid gap-3 rounded-md p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
                  <ConditionBuilder attrs={FW_ATTRS} groups={rule.conditions} onChange={(g: Groups) => setRule({ ...rule, conditions: g })} />
                  <ActionBuilder actions={FW_ACTIONS} value={rule.action} onChange={(action) => setRule({ ...rule, action })} />
                </div>
              </div>
              {shown && error && <p role="alert" className="text-red">{error}</p>}
            </div>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// -- IP blocks and bypasses -------------------------------------------------------------------------------------------------
function IpDialog({ fw, kind, id }: { fw: Fw; kind: "ip" | "bypass"; id: string }) {
  const list = kind === "ip" ? fw.draft?.ip_blocks : fw.draft?.bypasses;
  const existing = id === "new" ? undefined : list?.find((e) => e.id === id);
  const [e, setE] = useState<IpEntry>(() => existing ?? { id: uid(kind), ip: str(fw.search.value) ?? "", host: "*", note: "" });
  const [shown, setShown] = useState(false);
  const error = ipError(e.ip) ?? hostError(e.host);
  const noun = kind === "ip" ? "IP Block Rule" : "System Bypass Rule";
  const close = () => closeParams(fw, kind, "value");
  const save = async () => {
    setShown(true);
    if (error) return;
    const key = kind === "ip" ? "ip_blocks" : "bypasses";
    const entry = { ...e, ip: e.ip.trim(), host: e.host.trim() };
    if (await fw.stage((c) => ({ ...c, [key]: existing ? c[key].map((x) => (x.id === entry.id ? entry : x)) : [...c[key], entry] }))) close();
  };
  return (
    <Dialog.Root open onOpenChange={(o) => !o && close()}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className="td-dialog fixed left-1/2 top-[14vh] z-50 w-[min(480px,calc(100vw-32px))] -translate-x-1/2 rounded-lg bg-surface p-6 shadow-popover outline-none">
          <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{existing ? `Edit ${noun}` : `Add ${noun}`}</Dialog.Title>
          <Dialog.Description className="mt-1 text-muted">{kind === "ip" ? "Deny traffic from an address or range." : "Skip the system mitigations for an address or range. Requests count toward your bill."}</Dialog.Description>
          <div className="mt-4 grid gap-4">
            <Field label="IP Address or CIDR"><Input aria-label="IP Address or CIDR" placeholder="127.0.0.1/24" className="font-mono" value={e.ip} onChange={(x) => setE({ ...e, ip: x.target.value })} /></Field>
            <Field label="Host"><Input aria-label="Host" placeholder="*, *.example.com" className="font-mono" value={e.host} onChange={(x) => setE({ ...e, host: x.target.value })} /></Field>
            <Field label="Note"><Input aria-label="Note" value={e.note} onChange={(x) => setE({ ...e, note: x.target.value })} maxLength={200} /></Field>
            {shown && error && <p role="alert" className="text-red">{error}</p>}
          </div>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={close}>Cancel</Button>
            <Button variant="primary" onClick={() => void save()}>{existing ? "Save" : `Add ${noun}`}</Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function IpTable({ fw, kind, rows, empty }: { fw: Fw; kind: "ip" | "bypass"; rows: IpEntry[]; empty: string }) {
  const key = kind === "ip" ? "ip_blocks" : "bypasses";
  return (
    <DataTable
      bare
      rows={rows}
      getKey={(e) => e.id}
      empty={<p className="p-6 text-center text-muted">{empty}</p>}
      columns={[
        { id: "host", header: "Host", cell: (e) => (e.host === "*" ? "All hosts" : <span className="font-mono">{e.host}</span>) },
        { id: "ip", header: "IP Address", cell: (e) => <span className="font-mono">{e.ip}</span> },
        { id: "note", header: "Note", cell: (e) => <span className="text-muted">{e.note || "—"}</span> },
        {
          id: "menu",
          header: "",
          className: "w-12",
          cell: (e) => (
            <Menu>
              <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${e.ip}`} disabled={!fw.canEdit}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => fw.set({ [kind]: e.id })}>Edit</MenuItem>
                <MenuItem className="text-red" onSelect={() => void fw.stage((c) => ({ ...c, [key]: c[key].filter((x) => x.id !== e.id) }))}>Delete</MenuItem>
              </MenuContent>
            </Menu>
          ),
        },
      ]}
    />
  );
}

// -- custom rules -----------------------------------------------------------------------------------------------------------
function RuleRow({ fw, r, i, n }: { fw: Fw; r: FwRule; i: number; n: number }) {
  const [del, setDel] = useState(false);
  const move = (d: number) => void fw.stage((c) => {
    const rules = [...c.rules];
    const [x] = rules.splice(i, 1);
    rules.splice(i + d, 0, x!);
    return { ...c, rules };
  });
  return (
    <li className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-0">
      <div className="flex flex-col">
        <button aria-label={`Move ${r.name} up`} disabled={i === 0 || !fw.canEdit} onClick={() => move(-1)} className="text-muted hover:text-fg disabled:opacity-30"><ArrowUp className="size-3.5" strokeWidth={1.5} /></button>
        <button aria-label={`Move ${r.name} down`} disabled={i === n - 1 || !fw.canEdit} onClick={() => move(1)} className="text-muted hover:text-fg disabled:opacity-30"><ArrowDown className="size-3.5" strokeWidth={1.5} /></button>
      </div>
      <div className="min-w-0 flex-1">
        <div className="font-medium">{r.name}</div>
        <div className="truncate text-[13px] text-muted">{describeGroups(r.conditions, FW_ATTRS)}</div>
      </div>
      <Pill>{actionLabel(r.action.action)}</Pill>
      <Switch label={`Enable ${r.name}`} checked={r.enabled} disabled={!fw.canEdit} onChange={(v) => void fw.stage((c) => ({ ...c, rules: c.rules.map((x) => (x.id === r.id ? { ...x, enabled: v } : x)) }))} />
      <Menu>
        <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${r.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
        <MenuContent>
          <MenuItem disabled={!fw.canEdit} onSelect={() => fw.set({ rule: r.id })}>Edit</MenuItem>
          <MenuItem disabled={!fw.canEdit} onSelect={() => void fw.stage((c) => ({ ...c, rules: [...c.rules.slice(0, i + 1), { ...r, id: uid("r"), name: `${r.name} (copy)` }, ...c.rules.slice(i + 1)] }))}>Duplicate</MenuItem>
          <MenuItem disabled={!fw.canEdit} className="text-red" onSelect={() => setDel(true)}>Delete</MenuItem>
        </MenuContent>
      </Menu>
      <ConfirmDialog open={del} onOpenChange={setDel} title="Delete rule?" description={`“${r.name}” will be removed from the draft. It stays live until you publish.`} confirmLabel="Delete" tone="danger" onConfirm={() => fw.stage((c) => ({ ...c, rules: c.rules.filter((x) => x.id !== r.id) }))} />
    </li>
  );
}

function Section({ title, description, action, children }: { title: string; description?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="mt-8">
      <h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</h2>
      <Card className="mt-3">
        <CardHeader>
          <div className="max-w-xl text-muted">{description}</div>
          <div className="flex items-center gap-2">{action}</div>
        </CardHeader>
        {children}
      </Card>
    </section>
  );
}

function ExecutionOrder({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Execution Order" description="Firewall rules run in order from top to bottom. The first one that denies, challenges or bypasses ends the request." footer={<Button variant="secondary" onClick={() => onOpenChange(false)}>Close</Button>}>
      <ol className="relative my-2">
        {EXEC_ORDER.map((s, i) => (
          <li key={s.id} className="relative flex gap-4 pb-6 last:pb-0">
            {i < EXEC_ORDER.length - 1 && <span aria-hidden className="absolute bottom-0 left-[13px] top-8 w-px bg-line" />}
            <span aria-hidden className="relative z-10 flex size-7 shrink-0 items-center justify-center rounded-full bg-bg text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)]">{i + 1}</span>
            <div>
              <div className="font-medium">{s.label}</div>
              <div className="text-[13px] text-muted">{s.kind}</div>
              <div className="mt-0.5 text-muted">{s.hint}</div>
            </div>
          </li>
        ))}
      </ol>
    </Sheet>
  );
}

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function FirewallRules() {
  const fw = useFw();
  const [order, setOrder] = useState(false);
  const [attack, setAttack] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const d = fw.draft;
  const lim = fw.limits?.firewall;
  const rules = d?.rules ?? [];
  const ruleParam = str(fw.search.rule);
  const ipParam = str(fw.search.ip);
  const bypassParam = str(fw.search.bypass);
  const addDisabled = (n: number, max?: number) => !fw.canEdit || (max !== undefined && n >= max);
  const importJson = async (f: File) => {
    try {
      const parsed = JSON.parse(await f.text()) as Partial<FwRule>[];
      if (!Array.isArray(parsed)) throw new Error("The file should hold a list of rules.");
      const incoming = parsed.map((r) => ({ id: uid("r"), name: String(r.name ?? ""), description: String(r.description ?? ""), conditions: r.conditions ?? [], action: r.action ?? defaultAction(FW_ACTIONS[1]!), enabled: r.enabled !== false }) as FwRule);
      for (const r of incoming) {
        const e = ruleError(r);
        if (e) throw new Error(`${r.name || "A rule"}: ${e}`);
      }
      if (await fw.stage((c) => ({ ...c, rules: [...c.rules, ...incoming] }))) toast.success(`Imported ${incoming.length} rule${incoming.length === 1 ? "" : "s"}`);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not read that file");
    }
  };
  return (
    <div className="mx-auto max-w-6xl p-6">
      <FwHeader fw={fw} title="Rules" />
      <div className="flex items-center justify-between gap-3 rounded-md bg-surface px-4 py-3 shadow-card">
        <span className="flex items-center gap-2 text-muted"><Info className="size-4" strokeWidth={1.5} /> Firewall rules run in order from top to bottom.</span>
        <Button variant="secondary" onClick={() => setOrder(true)}><ListOrdered strokeWidth={1.5} /> View Execution Order</Button>
      </div>

      <Section title="DDoS Mitigations and System Bypasses" description="Skip the system mitigations for these IP addresses and CIDR ranges. Requests count toward your bill." action={<Tooltip content={lim?.bypasses === 0 ? "Part of Pro" : "Add a bypass"}><span><Button variant="secondary" disabled={addDisabled(d?.bypasses.length ?? 0, lim?.bypasses)} onClick={() => fw.set({ bypass: "new" })}><Plus strokeWidth={1.5} /> Add Bypass Rule</Button></span></Tooltip>}>
        <IpTable fw={fw} kind="bypass" rows={d?.bypasses ?? []} empty="No system bypass rules yet." />
      </Section>

      <Section title="IP Blocking" description="Deny traffic from these addresses and ranges." action={<Button variant="secondary" disabled={addDisabled(d?.ip_blocks.length ?? 0, lim?.ip_blocks)} onClick={() => fw.set({ ip: "new" })}><Plus strokeWidth={1.5} /> Add IP</Button>}>
        <IpTable fw={fw} kind="ip" rows={d?.ip_blocks ?? []} empty="No IP blocking rules yet." />
      </Section>

      <Section
        title="Project rules"
        description="Configure rules to log, deny, challenge, bypass, or rate limit traffic. Changes apply without redeployment."
        action={
          <>
            <Button variant="secondary" disabled={addDisabled(rules.filter((r) => !isRateLimit(r)).length, lim?.rules)} onClick={() => fw.set({ rule: "new" })}><Plus strokeWidth={1.5} /> Add Rule</Button>
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More rule actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => download("firewall-rules.json", JSON.stringify(rules.map(({ id: _id, ...r }) => r), null, 2))}>Export JSON</MenuItem>
                <MenuItem disabled={!fw.canEdit} onSelect={() => file.current?.click()}>Import JSON</MenuItem>
              </MenuContent>
            </Menu>
            <input ref={file} type="file" accept="application/json,.json" aria-label="Import rules file" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) void importJson(f); e.target.value = ""; }} />
          </>
        }
      >
        {rules.length === 0 ? <p className="p-6 text-center text-muted">No Custom Rules Yet</p> : <ul>{rules.map((r, i) => <RuleRow key={r.id} fw={fw} r={r} i={i} n={rules.length} />)}</ul>}
      </Section>

      <Section title="WAF Managed Rulesets" description="Rulesets maintained for you. They run after your own rules.">
        <ul>
          <li className="flex items-center gap-3 border-b border-line px-4 py-3">
            <div className="flex-1"><div className="font-medium">Known Bad Bots</div><div className="text-[13px] text-muted">User agents of scrapers and headless browsers that are known to misbehave.</div></div>
            <Select label="Known Bad Bots" value={d?.known_bad_bots ?? "off"} onChange={(v) => void fw.stage((c) => ({ ...c, known_bad_bots: v }))} options={[{ value: "off", label: "Off" }, { value: "log", label: "Log" }, { value: "deny", label: "Deny" }]} className="w-28 justify-between" />
          </li>
          <li className="flex items-center gap-3 px-4 py-3 text-muted">
            <div className="flex-1"><div className="font-medium text-fg">OWASP Core Ruleset</div><div className="text-[13px]">Generic attack signatures (SQL injection, XSS).</div></div>
            <Pill>Coming soon</Pill>
          </li>
        </ul>
      </Section>

      <Section title="Danger Zone" description="Attack Mode challenges every visitor. It applies immediately and is not staged.">
        <div className="flex items-center justify-between gap-3 p-4">
          <div><div className="font-medium">Attack Mode</div><div className="text-muted">{fw.state?.attack.enabled ? "On: visitors are being challenged." : "Off."}</div></div>
          <Button variant="danger" disabled={!fw.canPublish} onClick={() => setAttack(true)}><ShieldAlert strokeWidth={1.5} /> {fw.state?.attack.enabled ? "Disable Attack Mode" : "Enable Attack Mode"}</Button>
        </div>
      </Section>

      <ExecutionOrder open={order} onOpenChange={setOrder} />
      <AttackModeDialog fw={fw} open={attack} onOpenChange={setAttack} />
      {ruleParam && d && <RuleEditor key={ruleParam} fw={fw} id={ruleParam} />}
      {ipParam && d && <IpDialog key={ipParam} fw={fw} kind="ip" id={ipParam} />}
      {bypassParam && d && <IpDialog key={bypassParam} fw={fw} kind="bypass" id={bypassParam} />}
    </div>
  );
}
