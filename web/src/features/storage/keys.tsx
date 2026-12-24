import { KeyRound, MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useBlobCredentials, useCredentialMutations } from "@/api/blob";
import { EmptyState } from "@/components/app/empty-state";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { RadioCards } from "@/components/ui/radio-card";
import { Select } from "@/components/ui/select";
import { EXPIRIES, MAX_ACTIVE_KEYS, TOKEN_KINDS, maskedSecret, maskedToken, tokenKindLabel, type BlobAccessKey, type BlobStore, type BlobToken, type TokenKind } from "@/lib/blob";
import { when } from "@/lib/format";
import { RevealDialog } from "./credentials";
import { Modal, regionLabel, useStorage, type Storage } from "./shared";
import { StoreShell } from "./store";
import { useBlobRegions } from "@/api/blob";

const statusOf = (x: { status: "active" | "revoked"; expires_at?: string | null }) => (x.status === "revoked" ? "Revoked" : x.expires_at && new Date(x.expires_at) < new Date() ? "Expired" : "Active");
const StatusPill = ({ x }: { x: { status: "active" | "revoked"; expires_at?: string | null } }) => {
  const label = statusOf(x);
  return <Pill className={label === "Active" ? "text-teal" : "text-muted"}>{label}</Pill>;
};

type Reveal = { title: string; description: string; items: { label: string; value: string; secret?: boolean }[]; filename: string };

function NewKey({ onClose, onMade, s, st }: { onClose: () => void; onMade: (r: Reveal) => void; s: Storage; st: BlobStore }) {
  const m = useCredentialMutations(s.org, st.id);
  const [name, setName] = useState("");
  const [shown, setShown] = useState(false);
  const bad = name.trim() ? undefined : "Give the key a name, like ci-uploads.";
  const run = () => {
    setShown(true);
    if (bad) return;
    m.createKey.mutateAsync(name.trim()).then((r) => { onClose(); onMade({ title: "Access key created", description: "Use these with any S3 client. The secret is shown only now.", items: [{ label: "Access Key ID", value: r.key.access_key_id }, { label: "Secret Access Key", value: r.secret_access_key, secret: true }], filename: `${st.name}-access-key.csv` }); }, (e: Error) => toast.error(e.message));
  };
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Create Access Key" description="An S3 key pair for tools like rclone, the AWS CLI and any S3 SDK." footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={m.createKey.isPending} onClick={run}>Create</Button></>}>
      <Field label="Name"><Input aria-label="Key name" value={name} maxLength={64} placeholder="ci-uploads" onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && run()} /></Field>
      {shown && bad && <p role="alert" className="mt-2 text-red">{bad}</p>}
    </Modal>
  );
}

function NewToken({ onClose, onMade, s, st }: { onClose: () => void; onMade: (r: Reveal) => void; s: Storage; st: BlobStore }) {
  const m = useCredentialMutations(s.org, st.id);
  const [name, setName] = useState("");
  const [kind, setKind] = useState<TokenKind>("read_write");
  const [days, setDays] = useState("");
  const run = () =>
    m.createToken.mutateAsync({ kind, name: name.trim() || undefined, expires_in_days: days ? Number(days) : null }).then((r) => { onClose(); onMade({ title: "Token created", description: "Use it as the token for @transform/blob. It is shown only now.", items: [{ label: "Token", value: r.value, secret: true }], filename: `${st.name}-token.csv` }); }, (e: Error) => toast.error(e.message));
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Create Token" description="For the @transform/blob SDK and the REST API." footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={m.createToken.isPending} onClick={() => void run()}>Create</Button></>}>
      <div className="grid gap-4">
        <Field label="Name (optional)"><Input aria-label="Token name" value={name} maxLength={64} placeholder="local development" onChange={(e) => setName(e.target.value)} /></Field>
        <RadioCards label="Token kind" value={kind} onChange={setKind} options={TOKEN_KINDS} />
        <Field label="Expires"><Select label="Expires" value={days} onChange={setDays} options={EXPIRIES} className="w-48 justify-between" /></Field>
      </div>
    </Modal>
  );
}

function Section({ title, description, action, children }: { title: string; description: string; action: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="mb-8">
      <div className="mb-3 flex items-start justify-between gap-3">
        <div><h2 className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</h2><p className="text-muted">{description}</p></div>
        {action}
      </div>
      {children}
    </section>
  );
}

function KeysBody({ s, st }: { s: Storage; st: BlobStore }) {
  const q = useBlobCredentials(s.org, st.id);
  const m = useCredentialMutations(s.org, st.id);
  const regions = useBlobRegions(s.org).data;
  const [dialog, setDialog] = useState<"key" | "token">();
  const [reveal, setReveal] = useState<Reveal>();
  const [revoke, setRevoke] = useState<{ kind: "key" | "token"; id: string; name: string }>();
  const keys = q.data?.access_keys ?? [];
  const tokens = q.data?.tokens ?? [];
  const activeKeys = keys.filter((k) => k.status === "active").length;
  const info: [string, string][] = [["Endpoint", st.s3_endpoint], ["Bucket", st.id], ["Region", regionLabel(regions, st.region)]];
  return (
    <div className="min-w-0">
      <dl className="mb-8 grid max-w-3xl gap-1 rounded-md bg-surface p-4 shadow-card" aria-label="S3 connection">
        {info.map(([k, v]) => (
          <div key={k} className="flex items-center gap-2"><dt className="w-24 shrink-0 text-muted">{k}</dt><dd className="min-w-0 break-all font-mono text-[13px]">{v}</dd>{k !== "Region" && <CopyButton value={v} label={`Copy ${k.toLowerCase()}`} />}</div>
        ))}
        <p className="mt-1 text-[13px] text-muted">Path-style addressing. Any S3 client works with this endpoint and a key pair.</p>
      </dl>

      <Section title="S3 Access Keys" description="A key pair for S3 clients. The secret is shown once, when you create the key." action={<Button variant="primary" disabled={!s.canAdmin || activeKeys >= MAX_ACTIVE_KEYS} title={s.canAdmin ? undefined : "Only admins can create access keys."} onClick={() => setDialog("key")}>Create Access Key</Button>}>
        <DataTable query={q} what="access keys"
          rows={keys}
          getKey={(k) => k.id}
          loading={q.isLoading}
          empty={<EmptyState icon={<KeyRound strokeWidth={1.5} />} title="No access keys">Create a key pair to use this store from any S3 client.</EmptyState>}
          columns={[
            { id: "name", header: "Name", sort: (k: BlobAccessKey) => k.name, cell: (k: BlobAccessKey) => <span className="font-medium">{k.name}{k.project_name && <span className="ml-2 font-normal text-muted">{k.project_name}</span>}</span> },
            { id: "id", header: "Access Key ID", cell: (k: BlobAccessKey) => <span className="flex items-center gap-1 font-mono text-[13px]">{k.access_key_id}<CopyButton value={k.access_key_id} label={`Copy ${k.name} access key ID`} /></span> },
            { id: "secret", header: "Secret", cell: (k: BlobAccessKey) => <span className="font-mono text-[13px] text-muted">{maskedSecret(k.secret_hint)}</span> },
            { id: "created", header: "Created", sort: (k: BlobAccessKey) => k.created_at, cell: (k: BlobAccessKey) => <span className="text-muted">{when(k.created_at)}</span> },
            { id: "used", header: "Last used", cell: (k: BlobAccessKey) => <span className="text-muted">{k.last_used_at ? when(k.last_used_at) : "Never"}</span> },
            { id: "status", header: "Status", cell: (k: BlobAccessKey) => <StatusPill x={k} /> },
            { id: "menu", header: "", className: "w-12", cell: (k: BlobAccessKey) => (
              <Menu>
                <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${k.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent><MenuItem disabled={!s.canAdmin || k.status === "revoked"} className="text-red" onSelect={() => setRevoke({ kind: "key", id: k.id, name: k.name })}>Revoke</MenuItem></MenuContent>
              </Menu>
            ) },
          ]}
        />
      </Section>

      <Section title="Tokens" description="For the @transform/blob SDK and the REST API. Connecting a project issues one for it." action={<Button variant="primary" disabled={!s.canEdit} title={s.canEdit ? undefined : "Only developers can create tokens."} onClick={() => setDialog("token")}>Create Token</Button>}>
        <DataTable query={q} what="tokens"
          rows={tokens}
          getKey={(t) => t.id}
          loading={q.isLoading}
          empty={<EmptyState icon={<KeyRound strokeWidth={1.5} />} title="No tokens">Create a token, or connect a project to issue one for it.</EmptyState>}
          columns={[
            { id: "name", header: "Name", sort: (t: BlobToken) => t.name, cell: (t: BlobToken) => <span className="font-medium">{t.name}</span> },
            { id: "token", header: "Token", cell: (t: BlobToken) => <span className="font-mono text-[13px] text-muted">{maskedToken(t)}</span> },
            { id: "kind", header: "Kind", cell: (t: BlobToken) => <Pill>{tokenKindLabel(t.kind)}</Pill> },
            { id: "conn", header: "Connection", cell: (t: BlobToken) => <span className="text-muted">{t.project_name ?? "—"}</span> },
            { id: "created", header: "Created", sort: (t: BlobToken) => t.created_at, cell: (t: BlobToken) => <span className="text-muted">{when(t.created_at)}</span> },
            { id: "expires", header: "Expires", cell: (t: BlobToken) => <span className="text-muted">{t.expires_at ? when(t.expires_at) : "Never"}</span> },
            { id: "status", header: "Status", cell: (t: BlobToken) => <StatusPill x={t} /> },
            { id: "menu", header: "", className: "w-12", cell: (t: BlobToken) => (
              <Menu>
                <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${t.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
                <MenuContent><MenuItem disabled={!s.canEdit || t.status === "revoked"} className="text-red" onSelect={() => setRevoke({ kind: "token", id: t.id, name: t.name })}>Revoke</MenuItem></MenuContent>
              </Menu>
            ) },
          ]}
        />
      </Section>

      {dialog === "key" && <NewKey s={s} st={st} onClose={() => setDialog(undefined)} onMade={setReveal} />}
      {dialog === "token" && <NewToken s={s} st={st} onClose={() => setDialog(undefined)} onMade={setReveal} />}
      {reveal && <RevealDialog {...reveal} onDone={() => setReveal(undefined)} />}
      <ConfirmDialog
        open={!!revoke}
        onOpenChange={(o) => !o && setRevoke(undefined)}
        tone="danger"
        title={revoke?.kind === "key" ? "Revoke access key?" : "Revoke token?"}
        description={revoke ? `${revoke.name} stops working at once. Anything that uses it gets an authentication error. This cannot be undone.` : undefined}
        confirmLabel="Revoke"
        onConfirm={() => (revoke!.kind === "key" ? m.revokeKey : m.revokeToken).mutateAsync(revoke!.id).then(() => toast.success("Revoked"))}
      />
    </div>
  );
}

export function StoreKeys() {
  const s = useStorage();
  return <StoreShell s={s} title="Keys">{(st) => <KeysBody s={s} st={st} />}</StoreShell>;
}
