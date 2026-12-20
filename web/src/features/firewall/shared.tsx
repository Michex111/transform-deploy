import { useRouter } from "@tanstack/react-router";
import { ChevronDown, MoreHorizontal, Plus, ShieldAlert } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { useFwMutations, useFwState } from "@/api/firewall";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { PageHeader } from "@/components/app/page-header";
import { StagedChanges } from "@/components/app/staged-changes";
import { TimeRange } from "@/components/app/time-range";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { RadioCards } from "@/components/ui/radio-card";
import { Dialog } from "radix-ui";
import { when } from "@/lib/format";
import { isRateLimit, type FwConfig, type FwState } from "@/lib/firewall";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { useUrlRange } from "@/components/app/time-range";
import { useParams, useSearch } from "@tanstack/react-router";
import { useSetSearch } from "@/lib/search";

let queue: Promise<unknown> = Promise.resolve();

/** Where a firewall page is, what is staged, and how to stage a change (a function of the draft: it saves the result). */
export function useFw() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const router = useRouter();
  const role = useRole(org);
  const limits = usePlatformLimits(org).data?.limits;
  const q = useFwState(org, se);
  const m = useFwMutations(org, se);
  const qc = useQueryClient();
  const range = useUrlRange("12h");
  const draft = q.data?.draft;
  const base = paths.serviceArea(org, projectId, se, "firewall");
  /**
   * Stage a change: edit a copy of the latest draft and save it. Changes run one after another, each starting from what the
   * last one saved, so two quick clicks both land. Resolves true if the server took it.
   */
  const stage = (edit: (c: FwConfig) => FwConfig): Promise<boolean> => {
    const run = async (): Promise<boolean> => {
      const cur = qc.getQueryData<FwState>(["fw", org, se, "config"])?.draft ?? draft;
      if (!cur) return false;
      try {
        await m.save.mutateAsync(edit(JSON.parse(JSON.stringify(cur)) as FwConfig));
        return true;
      } catch (e) {
        toast.error(e instanceof Error ? e.message : "Could not save the change");
        return false;
      }
    };
    const next = queue.then(run, run);
    queue = next;
    return next;
  };
  return {
    org, projectId, se, search, set, router, base, q, m, range, limits, gates: rangeGates(limits),
    state: q.data, draft, live: q.data?.live,
    canEdit: atLeast(role, "developer"),
    canPublish: atLeast(role, "admin"),
    stage,
    go: (sub: string, query?: Record<string, string>) => void router.history.push(`${base}${sub ? `/${sub}` : ""}${query ? `?${new URLSearchParams(query)}` : ""}`),
    used: { rules: (draft?.rules ?? []).filter((r) => !isRateLimit(r)).length, rate: (draft?.rules ?? []).filter(isRateLimit).length, ip: draft?.ip_blocks.length ?? 0, bypass: draft?.bypasses.length ?? 0 },
  };
}
export type Fw = ReturnType<typeof useFw>;

const HOURS = [
  { value: "1", title: "1 hour", description: "Then it turns itself off." },
  { value: "6", title: "6 hours", description: "Then it turns itself off." },
  { value: "24", title: "24 hours", description: "Then it turns itself off." },
  { value: "0", title: "Until I turn it off", description: "It stays on until you disable it." },
];
/** Attack Mode: every visitor is challenged until it ends. Turning it on asks how long; turning it off asks to confirm. Applies at once. */
export function AttackModeDialog({ fw, open, onOpenChange }: { fw: Fw; open: boolean; onOpenChange: (o: boolean) => void }) {
  const on = !!fw.state?.attack.enabled;
  const [hours, setHours] = useState("1");
  const run = (enabled: boolean) => fw.m.attack.mutateAsync({ enabled, hours: enabled ? Number(hours) : undefined }).then(() => toast.success(enabled ? "Attack Mode is on" : "Attack Mode is off"));
  if (on) return <ConfirmDialog open={open} onOpenChange={onOpenChange} title="Disable Attack Mode?" description="Visitors will no longer be challenged before they reach the service." confirmLabel="Disable Attack Mode" onConfirm={() => run(false)} />;
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className="td-dialog fixed left-1/2 top-[16vh] z-50 w-[min(520px,calc(100vw-32px))] -translate-x-1/2 rounded-lg bg-surface p-6 shadow-popover outline-none">
          <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">Enable Attack Mode</Dialog.Title>
          <Dialog.Description className="mt-2 text-muted">Every visitor has to pass a challenge before reaching the service. Use it while you are under attack; real visitors will notice. It applies immediately, without publishing.</Dialog.Description>
          <div className="mt-4"><RadioCards label="Duration" value={hours} onChange={setHours} options={HOURS} /></div>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button>
            <Button variant="danger" disabled={fw.m.attack.isPending} onClick={() => void run(true).then(() => onOpenChange(false), (e: Error) => toast.error(e.message))}><ShieldAlert strokeWidth={1.5} /> Enable Attack Mode</Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/**
 * The header of every firewall page: the title, then "Review Changes (n)" while something is staged, "Add New" (with how much
 * of the plan each kind has used) and a ··· menu. `extra` goes before them.
 */
export function FwHeader({ fw, title, description, extra, add = true }: { fw: Fw; title: string; description?: ReactNode; extra?: ReactNode; add?: boolean }) {
  const [attack, setAttack] = useState(false);
  const lim = fw.limits?.firewall;
  const item = (label: string, used: number, max: number | undefined, to: () => void, locked = false) => (
    <MenuItem disabled={!fw.canEdit || locked || (max !== undefined && used >= max)} onSelect={to}>
      {label}
      <span className="num text-muted">{used} / {max ?? "…"}</span>
    </MenuItem>
  );
  const changes = (fw.state?.changes ?? []).map((c) => ({ id: c.id, text: c.text, at: when(c.at) }));
  return (
    <>
      <PageHeader
        title={title}
        description={description}
        actions={
          <>
            {extra}
            <StagedChanges changes={changes} canPublish={fw.canPublish} onPublish={() => fw.m.publish.mutateAsync().then(() => toast.success("Published"))} onDiscard={() => fw.m.discard.mutateAsync()} />
            {add && (
              <Menu>
                <MenuTrigger asChild><Button variant="primary"><Plus strokeWidth={1.5} /> Add New <ChevronDown strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent>
                  {item("Rule", fw.used.rules, lim?.rules, () => fw.go("rules", { rule: "new" }))}
                  {item("Rate Limit", fw.used.rate, lim?.rate_limits, () => fw.go("rules", { rule: "new", kind: "ratelimit" }))}
                  {item("IP Block", fw.used.ip, lim?.ip_blocks, () => fw.go("rules", { ip: "new" }))}
                  {lim && lim.bypasses === 0 && (<><MenuSeparator /><MenuLabel>Upgrade to Pro</MenuLabel></>)}
                  {item("System Bypass", fw.used.bypass, lim?.bypasses, () => fw.go("rules", { bypass: "new" }), lim?.bypasses === 0)}
                </MenuContent>
              </Menu>
            )}
            <Menu>
              <MenuTrigger asChild><Button variant="secondary" size="icon" aria-label="More firewall actions"><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>
                <MenuItem onSelect={() => fw.go("rules")}>Configure Rules</MenuItem>
                <MenuItem onSelect={() => fw.go("audit-log")}>Audit Log</MenuItem>
                <MenuSeparator />
                <MenuItem disabled={!fw.canPublish} className="text-red" onSelect={() => setAttack(true)}>{fw.state?.attack.enabled ? "Disable Attack Mode" : "Enable Attack Mode"}</MenuItem>
              </MenuContent>
            </Menu>
          </>
        }
      />
      <AttackModeDialog fw={fw} open={attack} onOpenChange={setAttack} />
    </>
  );
}

/** The time range at the left of a firewall page's toolbar. */
export function FwRange({ fw }: { fw: Fw }) {
  return <TimeRange {...fw.range} gates={fw.gates} />;
}
