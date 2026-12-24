import { Link, useNavigate, useRouter } from "@tanstack/react-router";
import { ExternalLink, KeyRound, Mail, MoreHorizontal } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useAccountMutations, useIdentities, useIdentityMutations, useInviteMutations, useInvites, usePersonalTokenMutations, usePersonalTokens } from "@/api/account";
import { useMe } from "@/api/hooks";
import type { Identity, IdentityProvider, PersonalToken } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { GitHubMark, GoogleMark } from "@/components/app/logo";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Avatar } from "@/components/app/avatar";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { RevealDialog } from "@/features/storage/credentials";
import { Modal } from "@/features/storage/shared";
import { problem } from "@/features/service-settings/frame";
import { EXPIRIES } from "@/lib/blob";
import { when } from "@/lib/format";
import { paths } from "@/lib/paths";

function Frame({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title={title} description={description} />
      {children}
    </div>
  );
}

/** Your teams and the invitations waiting for you. */
export function AccountOverviewPage() {
  const me = useMe().data;
  const invites = useInvites();
  const m = useInviteMutations();
  const navigate = useNavigate();
  return (
    <Frame title="Overview" description="Your teams and invitations.">
      <section aria-labelledby="teams">
        <div className="mb-3 flex items-center justify-between">
          <h2 id="teams" className="text-xl font-semibold tracking-[-0.4px]">Teams</h2>
          <Button asChild variant="primary"><Link to="/new-team">Create Team</Link></Button>
        </div>
        <DataTable
          rows={me?.orgs ?? []}
          getKey={(o) => o.org.id}
          loading={!me}
          empty={<EmptyState icon={<KeyRound strokeWidth={1.5} />} title="No teams yet">Create one, or accept an invitation to join one.</EmptyState>}
          columns={[
            { id: "name", header: "Team", cell: (o) => <span className="flex items-center gap-2"><Avatar name={o.org.name} size={24} /><span className="font-medium">{o.org.name}</span><span className="text-muted">{o.org.slug}</span></span> },
            { id: "role", header: "Your role", cell: (o) => <Pill className="capitalize">{o.role}</Pill> },
            { id: "go", header: "", className: "w-24", cell: (o) => <NavLink href={paths.org(o.org.slug)} className="text-blue-text hover:underline">Open</NavLink> },
          ]}
        />
      </section>
      <section aria-labelledby="invites">
        <h2 id="invites" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Invitations</h2>
        <DataTable query={invites} what="your invitations"
          rows={invites.data ?? []}
          getKey={(i) => i.id}
          loading={invites.isLoading}
          empty={<EmptyState icon={<Mail strokeWidth={1.5} />} title="No invitations">When someone invites you to a team it shows up here.</EmptyState>}
          columns={[
            { id: "team", header: "Team", cell: (i) => <span><span className="font-medium">{i.org.name}</span> <span className="text-muted">as {i.role}, from {i.invited_by}</span></span> },
            { id: "when", header: "Sent", cell: (i) => <span className="text-muted">{when(i.created_at)}</span> },
            { id: "act", header: "", className: "w-48 text-right", cell: (i) => (
              <span className="inline-flex gap-2">
                <Button size="sm" variant="secondary" disabled={m.decline.isPending} aria-label={`Decline ${i.org.name}`} onClick={() => m.decline.mutate(i.id, { onSuccess: () => toast.success("Invitation declined"), onError: (e) => toast.error(problem(e, "Couldn't decline.")) })}>Decline</Button>
                <Button size="sm" variant="primary" disabled={m.accept.isPending} aria-label={`Accept ${i.org.name}`} onClick={() => m.accept.mutate(i.id, { onSuccess: () => { toast.success(`Joined ${i.org.name}`); void navigate({ to: "/$org", params: { org: i.org.slug } }); }, onError: (e) => toast.error(problem(e, "Couldn't accept.")) })}>Accept</Button>
              </span>
            ) },
          ]}
        />
      </section>
    </Frame>
  );
}

export function AccountSettingsPage() {
  const me = useMe().data;
  const m = useAccountMutations();
  const qc = useQueryClient();
  const router = useRouter();
  const [team, setTeam] = useState<string>();
  const [asking, setAsking] = useState(false);
  if (!me) return <Frame title="Settings" description="Your profile and preferences."><Skeleton className="h-64" /></Frame>;
  const current = me.default_org ?? me.orgs[0]?.org.slug ?? "";
  const picked = team ?? current;
  const ro = (label: string, value: string) => <Input aria-label={label} readOnly value={value} wrapperClassName="max-w-sm" />;
  return (
    <Frame title="Settings" description="Your profile and preferences.">
      <FormCard title="Profile" description="Your name, username and picture come from Transform ID, so they are the same everywhere you sign in."
        help={<a href="https://id.transform.example" target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-blue-text hover:underline">Manage in Transform ID <ExternalLink className="size-3.5" strokeWidth={1.5} /></a>}>
        <div className="grid gap-3">
          <div className="flex items-center gap-3"><Avatar name={me.user.display_name ?? me.user.username} size={40} /><div><div className="font-medium">{me.user.display_name}</div><div className="text-muted">{me.user.email}</div></div></div>
          <Field label="Username">{ro("Username", me.user.username)}</Field>
        </div>
      </FormCard>
      <FormCard title="Default team" description="The team the dashboard opens first." help="You can still switch from the sidebar."
        action={{ label: "Save", disabled: picked === current, pending: m.setDefaultOrg.isPending, onClick: () => m.setDefaultOrg.mutate(picked, { onSuccess: () => { toast.success("Default team saved"); setTeam(undefined); }, onError: (e) => toast.error(problem(e, "Couldn't save.")) }) }}>
        <Select label="Default team" value={picked} onChange={setTeam} options={me.orgs.map((o) => ({ value: o.org.slug, label: o.org.name }))} className="w-60 justify-between" />
      </FormCard>
      <FormCard tone="danger" title="Delete Account" description="Permanently delete your account, personal tokens and sign-ins. Teams you belong to keep their projects." help="A team you are the only owner of must be handed over or deleted first." action={{ label: "Delete Account", onClick: () => setAsking(true) }} />
      <ConfirmDialog open={asking} onOpenChange={setAsking} tone="danger" title="Delete your account?" requireText={me.user.username} confirmLabel="Delete Account" description="This cannot be undone."
        onConfirm={() => m.remove.mutateAsync(me.user.username).then(() => { qc.clear(); void router.navigate({ to: "/login", search: {} }); })} />
    </Frame>
  );
}

const PROVIDER_LABEL: Record<IdentityProvider, string> = { github: "GitHub", google: "Google", email: "Email" };
const ProviderIcon = ({ p }: { p: IdentityProvider }) => (p === "github" ? <GitHubMark className="size-4" /> : p === "google" ? <GoogleMark className="size-4" /> : <Mail className="size-4" strokeWidth={1.5} />);

export function AccountAuthenticationPage() {
  const q = useIdentities();
  const m = useIdentityMutations();
  const [drop, setDrop] = useState<Identity>();
  const only = (q.data?.items.length ?? 0) <= 1;
  return (
    <Frame title="Authentication" description="The ways you can sign in to Transform.">
      <section aria-labelledby="linked">
        <h2 id="linked" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Sign-in methods</h2>
        <DataTable query={q} what="your sign-in methods"
          rows={q.data?.items ?? []}
          getKey={(i) => i.provider}
          loading={q.isLoading}
          columns={[
            { id: "p", header: "Provider", cell: (i: Identity) => <span className="flex items-center gap-2 font-medium"><ProviderIcon p={i.provider} />{PROVIDER_LABEL[i.provider]}</span> },
            { id: "label", header: "Account", cell: (i: Identity) => <span className="font-mono text-[13px]">{i.label}</span> },
            { id: "since", header: "Linked", cell: (i: Identity) => <span className="text-muted">{when(i.linked_at)}</span> },
            { id: "x", header: "", className: "w-32 text-right", cell: (i: Identity) => <Button size="sm" variant="secondary" disabled={only} title={only ? "This is your only way to sign in." : undefined} aria-label={`Disconnect ${PROVIDER_LABEL[i.provider]}`} onClick={() => setDrop(i)}>Disconnect</Button> },
          ]}
        />
      </section>
      {(q.data?.available.length ?? 0) > 0 && (
        <section aria-labelledby="more">
          <h2 id="more" className="mb-3 text-xl font-semibold tracking-[-0.4px]">Add another</h2>
          <div className="flex flex-wrap gap-2">
            {q.data!.available.map((p) => (
              <Button key={p} variant="secondary" disabled={m.link.isPending} onClick={() => m.link.mutate(p, { onSuccess: (r) => (r.url ? void window.location.assign(r.url) : toast.success(`${PROVIDER_LABEL[p]} connected`)), onError: (e) => toast.error(problem(e, "Couldn't connect.")) })}>
                <ProviderIcon p={p} /> Connect {PROVIDER_LABEL[p]}
              </Button>
            ))}
          </div>
        </section>
      )}
      <ConfirmDialog open={!!drop} onOpenChange={(o) => !o && setDrop(undefined)} tone="danger" title={`Disconnect ${drop ? PROVIDER_LABEL[drop.provider] : ""}?`} confirmLabel="Disconnect" description="You will not be able to sign in with it any more."
        onConfirm={() => m.unlink.mutateAsync(drop!.provider).then(() => void toast.success("Disconnected"))} />
    </Frame>
  );
}

function NewToken({ onClose, onMade }: { onClose: () => void; onMade: (value: string) => void }) {
  const me = useMe().data;
  const m = usePersonalTokenMutations();
  const [name, setName] = useState("");
  const [scope, setScope] = useState("full");
  const [days, setDays] = useState("30");
  const [shown, setShown] = useState(false);
  const bad = name.trim() ? undefined : "Give the token a name, like laptop or CI.";
  const run = () => {
    setShown(true);
    if (bad) return;
    m.create.mutate({ name: name.trim(), scope, expires_in_days: days ? Number(days) : null }, { onSuccess: (r) => { onClose(); onMade(r.value); }, onError: (e) => toast.error(problem(e, "Couldn't create it.")) });
  };
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Create Token" description="A personal access token acts as you. Use it for the CLI and the API."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={m.create.isPending} onClick={run}>Create</Button></>}>
      <div className="grid gap-4">
        <Field label="Name"><Input aria-label="Token name" value={name} maxLength={64} placeholder="laptop" onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && run()} /></Field>
        {shown && bad && <p role="alert" className="text-red">{bad}</p>}
        <Field label="Scope"><Select label="Scope" value={scope} onChange={setScope} options={[{ value: "full", label: "Full account" }, ...(me?.orgs ?? []).map((o) => ({ value: o.org.slug, label: o.org.name }))]} className="w-full justify-between" /></Field>
        <Field label="Expires"><Select label="Expires" value={days} onChange={setDays} options={[...EXPIRIES.filter((e) => e.value !== "" ), { value: "", label: "No expiration" }]} className="w-48 justify-between" /></Field>
      </div>
    </Modal>
  );
}

export function AccountTokensPage() {
  const q = usePersonalTokens();
  const m = usePersonalTokenMutations();
  const [creating, setCreating] = useState(false);
  const [value, setValue] = useState<string>();
  const [drop, setDrop] = useState<PersonalToken>();
  return (
    <Frame title="Tokens" description="Personal access tokens for the CLI and the API.">
      <div className="flex items-start justify-between gap-3">
        <p className="text-muted">Send one as <code className="font-mono text-[13px] text-fg">Authorization: Bearer …</code> or run <code className="font-mono text-[13px] text-fg">transform login --token</code>.</p>
        <Button variant="primary" onClick={() => setCreating(true)}>Create Token</Button>
      </div>
      <DataTable query={q} what="your tokens"
        rows={q.data ?? []}
        getKey={(t) => t.id}
        loading={q.isLoading}
        empty={<EmptyState icon={<KeyRound strokeWidth={1.5} />} title="No tokens">Create one to use the CLI or API from a script.</EmptyState>}
        columns={[
          { id: "name", header: "Name", cell: (t: PersonalToken) => <span className="font-medium">{t.name}</span> },
          { id: "token", header: "Token", cell: (t: PersonalToken) => <span className="font-mono text-[13px] text-muted">trf_pat_••••{t.hint}</span> },
          { id: "scope", header: "Scope", cell: (t: PersonalToken) => <Pill>{t.scope === "full" ? "Full account" : t.scope}</Pill> },
          { id: "used", header: "Last used", cell: (t: PersonalToken) => <span className="text-muted">{t.last_used_at ? when(t.last_used_at) : "Never"}</span> },
          { id: "exp", header: "Expires", cell: (t: PersonalToken) => <span className="text-muted">{t.expires_at ? when(t.expires_at) : "Never"}</span> },
          { id: "menu", header: "", className: "w-12", cell: (t: PersonalToken) => (
            <Menu>
              <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${t.name}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent><MenuItem className="text-red" onSelect={() => setDrop(t)}>Revoke</MenuItem></MenuContent>
            </Menu>
          ) },
        ]}
      />
      {creating && <NewToken onClose={() => setCreating(false)} onMade={setValue} />}
      {value && <RevealDialog title="Token created" description="Copy it now. It is not shown again." items={[{ label: "Token", value, secret: true }]} filename="transform-token.csv" onDone={() => setValue(undefined)} />}
      <ConfirmDialog open={!!drop} onOpenChange={(o) => !o && setDrop(undefined)} tone="danger" title="Revoke token?" confirmLabel="Revoke" description={drop ? `${drop.name} stops working at once. Anything that uses it gets an authentication error.` : undefined}
        onConfirm={() => m.remove.mutateAsync(drop!.id).then(() => void toast.success("Token revoked"))} />
    </Frame>
  );
}
