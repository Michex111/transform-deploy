import { useRef, useState } from "react";
import { ApiError } from "@/api/client";
import { useSetEnv } from "@/api/org";
import { Button } from "@/components/ui/button";
import { Field, SecretInput } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { isEnvKey, parseDotenv, type EnvPair } from "@/lib/dotenv";
import { ProjectField, ServiceField, useScope } from "./scope";

type Kind = "secret" | "config";

/** Add environment variables to a service: one by hand, or several by pasting or importing `.env` text. */
export function EnvSheet({ org, initial, onClose, edit, scoped }: { org: string; initial: { projectId?: string; se?: string }; onClose: () => void; edit?: { key: string; secret: boolean; value: string | null }; scoped?: boolean }) {
  const scope = useScope(org, initial, "container");
  const save = useSetEnv(org, scope.seId);
  const [kind, setKind] = useState<Kind>(edit ? (edit.secret ? "secret" : "config") : "secret");
  const [key, setKey] = useState(edit?.key ?? "");
  const [value, setValue] = useState(edit?.value ?? "");
  const [batch, setBatch] = useState<EnvPair[]>([]);
  const [error, setError] = useState<string>();
  const file = useRef<HTMLInputElement>(null);

  const pairs: EnvPair[] = batch.length ? batch : key ? [{ key: key.trim(), value }] : [];
  const keyBad = !!key && !isEnvKey(key.trim());
  // A secret's value is never sent back, so editing one means typing the new value.
  const ready = pairs.length > 0 && pairs.every((p) => isEnvKey(p.key)) && !!scope.seId && !save.isPending && (!edit || value !== "");

  /** Text with several `KEY=value` lines (or one) replaces the fields; plain text is left to type normally. */
  function takeEnvText(text: string): boolean {
    const parsed = parseDotenv(text);
    if (parsed.length === 0) return false;
    if (parsed.length === 1) {
      setKey(parsed[0]!.key);
      setValue(parsed[0]!.value);
      setBatch([]);
    } else {
      setBatch(parsed);
      setKey("");
      setValue("");
    }
    return true;
  }

  async function submit() {
    setError(undefined);
    try {
      await save.mutateAsync({ set: pairs.map((p) => ({ key: p.key, value: p.value, secret: kind === "secret" })) });
      toast.success(pairs.length === 1 ? `Saved ${pairs[0]!.key}` : `Saved ${pairs.length} variables`, { description: "A running service restarts with the new values." });
      onClose();
    } catch (e) {
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't save.");
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={edit ? `Edit ${edit.key}` : "Add Environment Variable"} description={edit ? (edit.secret ? "A secret's value can't be read back. Enter a new value to replace it." : "Change the value or its type.") : "Variables are passed to the service as it starts."}
      footer={
        <>
          <div className="flex items-center gap-3">
            <Button variant="secondary" onClick={() => file.current?.click()}>Import .env</Button>
            <span className="hidden text-muted sm:inline">or paste .env contents in Key input</span>
            <input ref={file} type="file" hidden aria-label="Import .env file" onChange={async (e) => { const f = e.target.files?.[0]; if (f) takeEnvText(await f.text()); e.target.value = ""; }} />
          </div>
          <Button variant="primary" disabled={!ready} onClick={() => void submit()}>{save.isPending ? "Saving…" : "Save"}</Button>
        </>
      }>
      <div className="space-y-5 pb-4">
        {!scoped && !edit && <ProjectField scope={scope} />}
        {!scoped && !edit && <ServiceField scope={scope} />}
        <Field label="Type">
          <RadioCards label="Type" value={kind} onChange={setKind} options={[
            { value: "secret", title: "Secret", description: "You can't reveal this value after saving. Use for passwords, API keys, and tokens." },
            { value: "config", title: "Config", description: "Readable after saving for members with access. Use for non-sensitive values." },
          ]} />
        </Field>
        {batch.length > 0 ? (
          <Field label={`${batch.length} variables from .env`}>
            <ul className="overflow-hidden rounded-md bg-surface shadow-[0_0_0_1px_var(--ds-alpha-200)]">
              {batch.map((p) => (<li key={p.key} className="flex h-9 items-center justify-between border-b border-line px-3 font-mono text-[13px] last:border-0"><span>{p.key}</span><span className="text-muted">{kind === "secret" ? "••••••••" : p.value}</span></li>))}
            </ul>
            <Button variant="ghost" size="sm" className="mt-2" onClick={() => setBatch([])}>Clear</Button>
          </Field>
        ) : (
          <>
            <Field label="Key" hint={keyBad ? "Use letters, digits and underscores; don't start with a digit." : undefined}>
              <Input aria-label="Key" className="font-mono" placeholder="CLIENT_KEY…" value={key} readOnly={!!edit} onChange={(e) => setKey(e.target.value)}
                onPaste={(e) => { const t = e.clipboardData.getData("text"); if ((t.includes("\n") || t.includes("=")) && takeEnvText(t)) e.preventDefault(); }} />
            </Field>
            <Field label="Value">
              {kind === "secret" ? <SecretInput aria-label="Value" placeholder="Enter a value" value={value} onChange={(e) => setValue(e.target.value)} /> : <Input aria-label="Value" className="font-mono" placeholder="Enter a value" value={value} onChange={(e) => setValue(e.target.value)} />}
            </Field>
          </>
        )}
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}
