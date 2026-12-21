import { Check, Copy, Download, Eye, EyeOff, KeyRound, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useCredentialMutations } from "@/api/blob";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Sheet } from "@/components/ui/sheet";
import { TOKEN_KINDS, isSecretVar, prefixError, type BlobEnvLocal, type BlobStore, type TokenKind } from "@/lib/blob";
import { Modal, type Storage } from "./shared";

/** Copy text and say so; the clipboard is missing in some browsers and in tests. */
export function copyText(text: string, what = "Copied") {
  void navigator.clipboard?.writeText(text);
  toast.success(what);
}

/** Save text as a file. A no-op where the browser cannot make object URLs. */
export function downloadText(name: string, text: string, type = "text/csv") {
  if (typeof URL.createObjectURL !== "function") return;
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

const csvCell = (v: string) => (/[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v);

/**
 * A secret is shown here once. The dialog cannot be dismissed, and Done stays off, until the person has copied the
 * values or saved them to a file: there is no other way to see them again.
 */
export function RevealDialog({ title, description, items, filename, onDone }: { title: string; description: string; items: { label: string; value: string; secret?: boolean }[]; filename: string; onDone: () => void }) {
  const [saved, setSaved] = useState(false);
  const [shown, setShown] = useState(false);
  const all = items.map((i) => `${i.label}: ${i.value}`).join("\n");
  const csv = `${items.map((i) => csvCell(i.label)).join(",")}\n${items.map((i) => csvCell(i.value)).join(",")}\n`;
  return (
    <Modal
      open
      onOpenChange={(o) => { if (!o && saved) onDone(); }}
      title={title}
      description={description}
      footer={
        <>
          <Button variant="secondary" onClick={() => { downloadText(filename, csv); setSaved(true); }}><Download strokeWidth={1.5} /> Download .csv</Button>
          <Button variant="primary" disabled={!saved} onClick={onDone}>Done</Button>
        </>
      }
    >
      <div className="grid gap-3">
        {items.map((i) => (
          <div key={i.label}>
            <div className="mb-1 text-[13px] text-muted">{i.label}</div>
            <div className="flex items-center gap-1 rounded-md bg-[var(--ds-gray-100)] pl-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
              <code className="min-w-0 flex-1 truncate py-2 font-mono text-[13px]" aria-label={i.label}>{i.secret && !shown ? "•".repeat(Math.min(i.value.length, 40)) : i.value}</code>
              {i.secret && <Button variant="ghost" size="icon" aria-label={shown ? "Hide secret" : "Show secret"} onClick={() => setShown((v) => !v)}>{shown ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}</Button>}
              <Button variant="ghost" size="icon" aria-label={`Copy ${i.label}`} onClick={() => { copyText(i.value, `${i.label} copied`); setSaved(true); }}><Copy strokeWidth={1.5} /></Button>
            </div>
          </div>
        ))}
        <p role="note" className="flex items-start gap-2 text-amber"><TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.5} />This will not be shown again. Copy it or download it now.</p>
        <Button variant="secondary" className="justify-self-start" onClick={() => { copyText(all, "Copied everything"); setSaved(true); }}><Copy strokeWidth={1.5} /> Copy all</Button>
      </div>
    </Modal>
  );
}

/**
 * The ".env.local" sheet from the store's header: choose a prefix and token kind, generate fresh credentials once, and
 * copy the lines. Until then the secrets are placeholders, because the server never keeps a secret it can show again.
 */
export function EnvLocalSheet({ s, st, open, onOpenChange }: { s: Storage; st: BlobStore; open: boolean; onOpenChange: (o: boolean) => void }) {
  const m = useCredentialMutations(s.org, st.id);
  const [prefix, setPrefix] = useState(st.connections[0]?.prefix ?? "BLOB");
  const [kind, setKind] = useState<TokenKind>("read_write");
  const [s3, setS3] = useState(false);
  const [made, setMade] = useState<BlobEnvLocal>();
  const [shown, setShown] = useState<Record<string, boolean>>({});
  const bad = prefixError(prefix);
  const generate = () =>
    m.envLocal.mutateAsync({ prefix, token_kind: kind, s3 }).then((r) => { setMade(r); setShown({}); }, (e: Error) => toast.error(e.message));
  const close = (o: boolean) => {
    onOpenChange(o);
    if (!o) { setMade(undefined); setShown({}); }
  };
  const preview = [`${prefix}_STORE_ID`, `${prefix}_${kind === "read_write" ? "READ_WRITE" : "READ_ONLY"}_TOKEN`, ...(s3 ? [`${prefix}_S3_ENDPOINT`, `${prefix}_ACCESS_KEY_ID`, `${prefix}_SECRET_ACCESS_KEY`] : [])];
  const rows = made ? made.vars : preview.map((key) => ({ key, value: key.endsWith("_STORE_ID") ? st.id : key.endsWith("_S3_ENDPOINT") ? st.s3_endpoint : "", secret: isSecretVar(key) || key.endsWith("_ACCESS_KEY_ID") }));
  return (
    <Sheet
      open={open}
      onOpenChange={close}
      title=".env.local"
      description="Variables for running code against this store on your own machine."
      footer={
        made ? (
          <>
            <Button variant="secondary" onClick={() => copyText(made.content, "Copied")}><Copy strokeWidth={1.5} /> Copy all</Button>
            <Button variant="primary" onClick={() => close(false)}>Done</Button>
          </>
        ) : (
          <>
            <Button variant="secondary" onClick={() => close(false)}>Cancel</Button>
            <Button variant="primary" disabled={!!bad || m.envLocal.isPending || !s.canEdit} onClick={() => void generate()}><KeyRound strokeWidth={1.5} /> Generate credentials</Button>
          </>
        )
      }
    >
      <div className="grid gap-4 pb-4">
        {!made && (
          <>
            <Field label="Custom Environment Variable Prefix"><Input aria-label="Environment variable prefix" className="font-mono" value={prefix} onChange={(e) => setPrefix(e.target.value.toUpperCase())} /></Field>
            {bad && <p role="alert" className="text-red">{bad}</p>}
            <RadioCards label="Token kind" value={kind} onChange={setKind} options={TOKEN_KINDS} />
            <label className="flex items-center gap-2" title={s.canAdmin ? undefined : "Only admins can create S3 keys."}><input type="checkbox" disabled={!s.canAdmin} checked={s3} onChange={(e) => setS3(e.target.checked)} /> Include S3 credentials</label>
          </>
        )}
        <div role="group" aria-label="Variables" className="overflow-hidden rounded-md bg-surface font-mono text-[13px] shadow-card">
          {rows.map((v) => {
            const hidden = made && v.secret && !shown[v.key];
            return (
              <div key={v.key} className="flex items-center gap-2 border-b border-line px-3 py-2 last:border-b-0">
                <span className="shrink-0 text-muted">{v.key}=</span>
                <span className="min-w-0 flex-1 truncate" aria-label={`${v.key} value`}>{!made ? (v.value || "‹generated›") : hidden ? "•".repeat(24) : v.value}</span>
                {made && v.secret && <Button variant="ghost" size="icon" aria-label={`${shown[v.key] ? "Hide" : "Show"} ${v.key}`} onClick={() => setShown((x) => ({ ...x, [v.key]: !x[v.key] }))}>{shown[v.key] ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}</Button>}
                {made && <Button variant="ghost" size="icon" aria-label={`Copy ${v.key}`} onClick={() => copyText(`${v.key}=${v.value}`)}><Copy strokeWidth={1.5} /></Button>}
              </div>
            );
          })}
        </div>
        {made ? (
          <p role="note" className="flex items-start gap-2 text-amber"><TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.5} />These values will not be shown again. Put them in .env.local and keep that file out of git. Revoke them any time on the Keys page.</p>
        ) : (
          <p className="text-muted">Generating creates a new token{s3 ? " and an S3 access key" : ""} named “.env.local”. {s.canEdit ? "" : "Only developers can generate credentials."}</p>
        )}
        {made && <p className="flex items-center gap-1.5 text-muted"><Check className="size-4 text-teal" strokeWidth={1.5} /> Credentials created.</p>}
      </div>
    </Sheet>
  );
}
