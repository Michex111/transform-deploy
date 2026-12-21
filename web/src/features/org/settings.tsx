import { useParams, useRouter } from "@tanstack/react-router";
import { useState } from "react";
import { useDeleteOrg } from "@/api/billing";
import { useMe } from "@/api/hooks";
import { useMemberMutations } from "@/api/org";
import { ConfirmDialog } from "@/components/ui/confirm";
import { toast } from "@/components/ui/toaster";
import { PageHeader } from "@/components/app/page-header";
import { CopyButton } from "@/components/ui/copy-button";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { when } from "@/lib/format";

/** Read-only for now: the API has no endpoint to rename an organization. Each value can be copied. */
export function OrgSettingsPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const me = useMe().data;
  const m = me?.orgs.find((x) => x.org.slug === org);
  const router = useRouter();
  const leave = useMemberMutations(org).remove;
  const del = useDeleteOrg(org);
  const [asking, setAsking] = useState<"leave" | "delete">();
  if (!m) return null;
  const owner = m.role === "owner";
  // Leaving or deleting changes the list of teams; go to whichever one is left, or the start page.
  const away = () => router.history.push("/");
  const field = (label: string, value: string) => <Input aria-label={label} readOnly value={value} className="font-mono" right={<CopyButton value={value} label={`Copy ${label.toLowerCase()}`} />} />;
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title="General" description="Details of this organization." />
      <FormCard title="Organization Name" description="The name shown in the sidebar and switcher." help="Renaming an organization isn't supported yet.">{field("Organization name", m.org.name)}</FormCard>
      <FormCard title="Organization Slug" description="Used in every URL of this organization, and by the CLI." help="The slug can't be changed.">{field("Organization slug", m.org.slug)}</FormCard>
      <FormCard title="Organization ID" description="Use this ID when contacting support or calling the API." help={`Created ${when(m.org.created_at)}.`}>{field("Organization ID", m.org.id)}</FormCard>
      <FormCard title="Your Role" description="What you can do in this organization." help="Ask an owner or admin to change it on the Members page."><span className="capitalize">{m.role}</span></FormCard>
      <FormCard tone="warning" title="Leave Team" description="You lose access to this team's projects. An owner can add you back." help="A team always keeps at least one owner." action={{ label: "Leave Team", onClick: () => setAsking("leave") }} />
      <FormCard tone="danger" title="Delete Team" description="Permanently delete this team and everything in it: projects, services, deployments, domains, stores and billing. This cannot be undone." help={owner ? "Only an owner can do this." : "This needs the owner role."} action={{ label: "Delete Team", disabled: !owner, onClick: () => setAsking("delete") }} />
      <ConfirmDialog open={asking === "leave"} onOpenChange={(o) => !o && setAsking(undefined)} title={`Leave ${m.org.name}?`} confirmLabel="Leave" description="You can only come back if an owner adds you again."
        onConfirm={() => leave.mutateAsync(me!.user.id).then(() => { toast.success(`You left ${m.org.name}`); away(); })} />
      <ConfirmDialog open={asking === "delete"} onOpenChange={(o) => !o && setAsking(undefined)} tone="danger" title={`Delete ${m.org.name}?`} requireText={m.org.slug} confirmLabel="Delete Team"
        description="Everything in this team is deleted for good, for every member."
        onConfirm={() => del.mutateAsync(m.org.slug).then(() => { toast.success(`Deleted ${m.org.name}`); away(); })} />
    </div>
  );
}
