import { useMemo, useRef, useState } from "react";
import { useSetEnv } from "@/api/org";
import type { EnvVar } from "@/api/types";
import { errorText } from "@/components/app/load-error";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Sheet } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { parseDotenv } from "@/lib/dotenv";

export type Change = "new" | "changed" | "replaced" | "unchanged";
const LABEL: Record<Change, string> = { new: "New", changed: "Changes", replaced: "Replaces secret", unchanged: "Same" };

/** What importing a line would do to the variables a service has. A secret's value is never sent back, so it can't be compared. */
export function changeOf(vars: EnvVar[], key: string, value: string): Change {
  const have = vars.find((v) => v.key === key);
  if (!have) return "new";
  if (have.secret) return "replaced";
  return have.value === value ? "unchanged" : "changed";
}

/** Paste or choose a .env file, see what it would change, then apply it. */
export function ImportEnvSheet({ org, se, vars, onClose }: { org: string; se: string; vars: EnvVar[]; onClose: () => void }) {
  const save = useSetEnv(org, se);
  const [text, setText] = useState("");
  const [secret, setSecret] = useState(true);
  const [error, setError] = useState<string>();
  const file = useRef<HTMLInputElement>(null);
  const rows = useMemo(() => parseDotenv(text).map((p) => ({ ...p, change: changeOf(vars, p.key, p.value) })), [text, vars]);
  const apply = rows.filter((r) => r.change !== "unchanged");

  async function submit() {
    setError(undefined);
    try {
      await save.mutateAsync({ set: apply.map((r) => ({ key: r.key, value: r.value, secret: vars.find((v) => v.key === r.key)?.secret ?? secret })) });
      toast.success(`Imported ${apply.length} variable${apply.length === 1 ? "" : "s"}`);
      onClose();
    } catch (e) {
      setError(errorText(e));
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Import .env" description="Nothing changes until you apply. Variables not in the file are left as they are."
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!apply.length || save.isPending} onClick={() => void submit()}>{save.isPending ? "Applying…" : `Apply ${apply.length} change${apply.length === 1 ? "" : "s"}`}</Button>
        </>
      }>
      <div className="space-y-4 pb-4">
        <textarea aria-label=".env contents" rows={8} value={text} onChange={(e) => setText(e.target.value)} placeholder={"DATABASE_URL=postgres://…\nLOG_LEVEL=info"} className="w-full rounded-md bg-surface p-3 font-mono text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)] outline-none placeholder:text-faint" />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <Button variant="secondary" size="sm" onClick={() => file.current?.click()}>Choose a file</Button>
          <input ref={file} type="file" hidden aria-label="Choose .env file" onChange={async (e) => { const f = e.target.files?.[0]; if (f) setText(await f.text()); e.target.value = ""; }} />
          <label className="flex items-center gap-2 text-muted"><Switch label="Store new variables as secrets" checked={secret} onChange={setSecret} /> Store new variables as secrets</label>
        </div>
        {text && !rows.length && <p role="alert" className="text-red">No KEY=value lines found.</p>}
        {rows.length > 0 && (
          <ul aria-label="Preview" className="divide-y divide-line rounded-md shadow-[0_0_0_1px_var(--ds-alpha-200)]">
            {rows.map((r) => (
              <li key={r.key} className="flex h-10 items-center gap-3 px-3">
                <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{r.key}</span>
                <Pill className={r.change === "new" ? "text-teal" : r.change === "unchanged" ? "text-faint" : "text-amber"}>{LABEL[r.change]}</Pill>
              </li>
            ))}
          </ul>
        )}
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}
