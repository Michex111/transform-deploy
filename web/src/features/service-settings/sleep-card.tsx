import { useEffect, useState } from "react";
import { NavLink } from "@/components/app/nav-link";
import { paths } from "@/lib/paths";
import { usePlatformLimits } from "@/api/platform";
import { useInstances, useServiceSettings, useUpdateSettings } from "@/api/service";
import { Select } from "@/components/ui/select";
import { FormCard } from "@/components/ui/form-card";
import { Switch } from "@/components/ui/switch";
import { Tooltip } from "@/components/ui/tooltip";
import { toast } from "@/components/ui/toaster";
import { atLeast, useRole } from "@/lib/roles";
import { problem } from "./frame";

export const SLEEP_AFTER = [5, 10, 15, 30, 60];
const val = (list: { key: string; value: string }[] | undefined, key: string) => list?.find((s) => s.key === key)?.value;

/**
 * "Sleep when idle": the pitch of the platform in one card. On a plan without always-on the switch is locked on and the
 * idle time is capped; a plan with it can keep the service awake.
 */
export function SleepCard({ org, seId }: { org: string; seId: string }) {
  const settings = useServiceSettings(org, seId).data?.settings;
  const limits = usePlatformLimits(org).data?.limits;
  const sleep = useInstances(org, seId).data?.sleep;
  const update = useUpdateSettings(org, seId);
  const canEdit = atLeast(useRole(org), "developer");
  const lockedOn = !!limits && !limits.always_on;
  const savedEnabled = lockedOn ? true : val(settings, "run.sleep.enabled") !== "false";
  const savedAfter = String(Math.min(Number(val(settings, "run.sleep.after") ?? 15), limits?.sleep_after_max_min ?? 60));
  const [enabled, setEnabled] = useState(savedEnabled);
  const [after, setAfter] = useState(savedAfter);
  useEffect(() => setEnabled(savedEnabled), [savedEnabled]);
  useEffect(() => setAfter(savedAfter), [savedAfter]);
  const options = SLEEP_AFTER.filter((m) => m <= (limits?.sleep_after_max_min ?? 60)).map((m) => ({ value: String(m), label: `${m} minutes` }));
  const dirty = enabled !== savedEnabled || after !== savedAfter;
  const save = () => {
    const set: Record<string, string> = {};
    if (enabled !== savedEnabled) set["run.sleep.enabled"] = String(enabled);
    if (after !== savedAfter) set["run.sleep.after"] = after;
    update.mutate({ set }, { onSuccess: () => toast.success("Saved sleep settings", { description: "Applied at once. No deployment needed." }), onError: (e) => toast.error(problem(e, "Couldn't save.")) });
  };
  const toggle = <Switch label="Sleep when idle" checked={enabled} disabled={!canEdit || lockedOn || !limits} onChange={setEnabled} />;
  return (
    <FormCard
      title="Sleep when idle"
      description="A service with no traffic sleeps, so it costs nothing, and wakes on the next request."
      help={!canEdit ? "This needs the developer role." : lockedOn ? <>Always-on is part of Pro. Your plan's services sleep when idle. <NavLink href={paths.billing(org)} className="text-blue-text hover:underline">Upgrade</NavLink></> : enabled ? undefined : "Always on: the service keeps running and answers without a wake-up."}
      action={{ label: "Save", disabled: !canEdit || !dirty, pending: update.isPending, onClick: save }}
    >
      <div className="grid gap-4">
        <div className="flex items-center justify-between gap-4">
          <div>
            <div className="font-medium">Sleep when idle</div>
            <div className="text-muted">{enabled ? "The service sleeps after a quiet spell." : "The service stays awake."}</div>
          </div>
          {lockedOn ? <Tooltip content="Always-on is part of Pro"><span>{toggle}</span></Tooltip> : toggle}
        </div>
        <div className="flex items-center justify-between gap-4">
          <div>
            <div className="font-medium">Sleep after</div>
            <div className="text-muted">How long without a request counts as idle.</div>
          </div>
          <Select label="Sleep after" value={after} onChange={setAfter} options={options} className="w-40 justify-between" />
        </div>
        <ul className="grid gap-1 text-muted">
          <li>Wakes on the next request{sleep?.wake_p50_ms != null ? <>, typically in <span className="text-fg">{sleep.wake_p50_ms} ms</span></> : ", usually in under 100 ms"}.</li>
          <li>Requests that arrive while it wakes wait; none are dropped.</li>
        </ul>
      </div>
    </FormCard>
  );
}
