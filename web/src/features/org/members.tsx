import { useParams, useSearch } from "@tanstack/react-router";
import { Ellipsis, Search, Users } from "lucide-react";
import { useState } from "react";
import { ApiError } from "@/api/client";
import { useMe } from "@/api/hooks";
import { useMemberMutations, useMembers } from "@/api/org";
import type { Member, Role } from "@/api/types";
import { Avatar } from "@/components/app/avatar";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { DataTable, type Column } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { Tooltip } from "@/components/ui/tooltip";
import { when } from "@/lib/format";
import { atLeast, ROLES, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";

const roleOptions = (actor: Role | undefined) => ROLES.map((r) => ({ value: r, label: r[0]!.toUpperCase() + r.slice(1), hint: r === "owner" && actor !== "owner" ? "Only owners can grant this" : undefined }));
const msg = (e: unknown) => (e instanceof ApiError ? (e.detail ?? e.title) : "Something went wrong.");

function InviteSheet({ org, actor, onClose }: { org: string; actor: Role | undefined; onClose: () => void }) {
  const { add } = useMemberMutations(org);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("developer");
  const [error, setError] = useState<string>();
  async function submit() {
    setError(undefined);
    try {
      const m = await add.mutateAsync({ email: email.trim(), role });
      toast.success(`Added ${m.display_name}`);
      onClose();
    } catch (e) {
      setError(msg(e));
    }
  }
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Add Team Member" description="They need to have signed in to Transform once."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!email.includes("@") || add.isPending} onClick={() => void submit()}>{add.isPending ? "Adding…" : "Add Member"}</Button></>}>
      <form className="space-y-5 pb-4" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
        <Field label="Email"><Input aria-label="Email" type="email" placeholder="name@example.com" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus /></Field>
        <Field label="Role" hint="Viewers can read; developers can deploy; admins manage the organization; owners can also grant ownership.">
          <Select label="Role" value={role} onChange={(r) => (r !== "owner" || actor === "owner") && setRole(r)} options={roleOptions(actor)} className="w-full justify-between" />
        </Field>
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </form>
    </Sheet>
  );
}

export function MembersPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const { invite } = useSearch({ strict: false }) as { invite?: string };
  const set = useSetSearch();
  const me = useMe().data?.user;
  const actor = useRole(org);
  const canManage = atLeast(actor, "admin");
  const q = useMembers(org);
  const { setRole, remove } = useMemberMutations(org);
  const [removing, setRemoving] = useState<Member>();
  const [text, setText] = useState("");
  const [only, setOnly] = useState<"all" | Role>("all");
  const needle = text.trim().toLowerCase();
  const shown = (q.data ?? []).filter((m) => (only === "all" || m.role === only) && (!needle || [m.display_name, m.username, m.email ?? ""].some((v) => v.toLowerCase().includes(needle))));

  // Owners are changed only by owners. Everyone else is changed by admins and up.
  const canChange = (m: Member) => canManage && (m.role !== "owner" || actor === "owner");

  const columns: Column<Member>[] = [
    { id: "name", header: "Member", sort: (m) => m.display_name.toLowerCase(), cell: (m) => (
      <span className="flex items-center gap-3"><Avatar name={m.display_name} size={28} /><span className="min-w-0"><span className="block truncate font-medium">{m.display_name}{m.user_id === me?.id && <span className="ml-2 text-muted">(you)</span>}</span><span className="block truncate text-muted">@{m.username}</span></span></span>
    ) },
    { id: "email", header: "Email", sort: (m) => m.email ?? "", cell: (m) => <span className="text-muted">{m.email ?? "—"}</span>, className: "hidden md:table-cell" },
    { id: "role", header: "Role", sort: (m) => ROLES.indexOf(m.role), cell: (m) => canChange(m) ? (
      <Select label={`Role of ${m.display_name}`} value={m.role} className="min-w-32 justify-between" options={roleOptions(actor)}
        onChange={(r) => setRole.mutate({ userId: m.user_id, role: r }, { onSuccess: () => toast.success(`${m.display_name} is now ${r}`), onError: (e) => toast.error(msg(e)) })} />
    ) : (
      <Tooltip content={canManage ? "Only owners can change an owner" : "Only admins can change roles"}><span className="inline-flex"><Pill className="capitalize">{m.role}</Pill></span></Tooltip>
    ) },
    { id: "joined", header: "Joined", sort: (m) => m.joined_at, cell: (m) => <span className="text-muted">{when(m.joined_at)}</span>, className: "hidden lg:table-cell" },
    { id: "actions", header: "", className: "w-12 text-right", cell: (m) => {
      const self = m.user_id === me?.id;
      if (!self && !canChange(m)) return null;
      return (
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${m.display_name}`}><Ellipsis strokeWidth={1.5} /></Button></MenuTrigger>
          <MenuContent><MenuItem className="text-red" onSelect={() => setRemoving(m)}>{self ? "Leave organization" : "Remove member"}</MenuItem></MenuContent>
        </Menu>
      );
    } },
  ];

  return (
    <div className="mx-auto max-w-5xl p-6">
      <PageHeader title="Members" description="People in this organization and what they can do."
        actions={canManage ? <Button variant="primary" onClick={() => set({ invite: "1" })}>Add Member</Button> : <Tooltip content="Only admins can add members"><span><Button disabled>Add Member</Button></span></Tooltip>} />
      <div className="mb-3 flex flex-wrap gap-2">
        <Input aria-label="Filter members" placeholder="Filter by name or email…" left={<Search strokeWidth={1.5} />} value={text} onChange={(e) => setText(e.target.value)} wrapperClassName="min-w-56 flex-1" />
        <Select label="Role" value={only} onChange={setOnly} className="min-w-36 justify-between" options={[{ value: "all", label: "All roles" }, ...ROLES.map((r) => ({ value: r, label: r[0]!.toUpperCase() + r.slice(1) }))]} />
      </div>
      <DataTable query={q} what="members" columns={columns} rows={shown} getKey={(m) => m.user_id} loading={q.isLoading} empty={needle || only !== "all" ? <EmptyState icon={<Users />} title="No matching members">Nobody matches this filter.</EmptyState> : <EmptyState icon={<Users />} title="No members">Nobody is in this organization yet.</EmptyState>} />
      {invite && canManage && <InviteSheet org={org} actor={actor} onClose={() => set({ invite: undefined })} />}
      <ConfirmDialog open={!!removing} onOpenChange={(o) => !o && setRemoving(undefined)} tone="danger"
        title={removing?.user_id === me?.id ? "Leave this organization?" : `Remove ${removing?.display_name}?`}
        description={removing?.user_id === me?.id ? "You will lose access to its projects." : "They will lose access to this organization's projects."}
        confirmLabel={removing?.user_id === me?.id ? "Leave" : "Remove"}
        onConfirm={() => remove.mutateAsync(removing!.user_id).then(() => { toast.success(removing?.user_id === me?.id ? "You left the organization" : `Removed ${removing?.display_name}`); })} />
    </div>
  );
}

