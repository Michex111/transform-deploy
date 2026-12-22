import { useEffect, useState } from "react";
import { useUpdateSettings } from "@/api/service";
import type { ServiceSettings } from "@/api/types";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/toaster";
import { cn } from "@/lib/cn";
import { problem } from "./frame";
import { SETTING_LABELS } from "./labels";

type Setting = ServiceSettings["settings"][number];

const FROM_LABEL = { override: "Override", "transform.yaml": "transform.yaml", default: "Default" } as const;

/** One setting as a form card: its doc, the value, where it comes from, and Save (off until the value changes). */
export function SettingCard({ org, serviceEnvId, s, canEdit }: { org: string; serviceEnvId: string; s: Setting; canEdit: boolean }) {
  const update = useUpdateSettings(org, serviceEnvId);
  const [value, setValue] = useState(s.value);
  useEffect(() => setValue(s.value), [s.value]);

  const done = (r: { push_id?: string | null }, what: string) => toast.success(what, { description: r.push_id ? "A deployment applies the change." : undefined });
  const save = () => update.mutate({ set: { [s.key]: value } }, { onSuccess: (r) => done(r, `Saved ${s.key}`), onError: (e) => toast.error(problem(e, "Couldn't save.")) });
  const reset = () => update.mutate({ unset: [s.key] }, { onSuccess: (r) => done(r, `Reset ${s.key}`), onError: (e) => toast.error(problem(e, "Couldn't reset.")) });
  const base = s.file !== undefined ? "transform.yaml" : "the default";

  const label = SETTING_LABELS[s.key];
  return (
    <FormCard
      title={label?.title ?? s.key}
      description={label ? <>{label.help} <code className="font-mono text-xs text-faint">{s.key}</code></> : s.doc}
      help={{ override: "Overridden here. transform.yaml is not changed.", "transform.yaml": "Set in transform.yaml. Saving overrides it for this service.", default: "Nothing sets this, so the default is used." }[s.from]}
      action={{ label: "Save", disabled: !canEdit || value === s.value, pending: update.isPending, onClick: save }}
    >
      <Input aria-label={s.key} className="font-mono" inputMode={s.kind === "string" ? undefined : "numeric"} value={value} readOnly={!canEdit} onChange={(e) => setValue(e.target.value)} />
      <div className="mt-3 flex flex-wrap items-center gap-2 text-muted">
        <Pill className={cn(s.from === "override" && "text-blue-text")}>{FROM_LABEL[s.from]}</Pill>
        {s.from === "override" && (
          <>
            {s.file !== undefined && <span>transform.yaml says <code className="font-mono text-[13px] text-fg">{s.file}</code>.</span>}
            {canEdit && <Button variant="ghost" size="sm" disabled={update.isPending} onClick={reset}>Reset to {base}</Button>}
          </>
        )}
      </div>
    </FormCard>
  );
}
