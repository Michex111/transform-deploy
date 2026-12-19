import { useParams } from "@tanstack/react-router";
import { useMe } from "@/api/hooks";
import { PageHeader } from "@/components/app/page-header";
import { CopyButton } from "@/components/ui/copy-button";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { when } from "@/lib/format";

/** Read-only for now: the API has no endpoint to rename an organization. Each value can be copied. */
export function OrgSettingsPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const m = useMe().data?.orgs.find((x) => x.org.slug === org);
  if (!m) return null;
  const field = (label: string, value: string) => <Input aria-label={label} readOnly value={value} className="font-mono" right={<CopyButton value={value} label={`Copy ${label.toLowerCase()}`} />} />;
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title="General" description="Details of this organization." />
      <FormCard title="Organization Name" description="The name shown in the sidebar and switcher." help="Renaming an organization isn't supported yet.">{field("Organization name", m.org.name)}</FormCard>
      <FormCard title="Organization Slug" description="Used in every URL of this organization, and by the CLI." help="The slug can't be changed.">{field("Organization slug", m.org.slug)}</FormCard>
      <FormCard title="Organization ID" description="Use this ID when contacting support or calling the API." help={`Created ${when(m.org.created_at)}.`}>{field("Organization ID", m.org.id)}</FormCard>
      <FormCard title="Your Role" description="What you can do in this organization." help="Ask an owner or admin to change it on the Members page."><span className="capitalize">{m.role}</span></FormCard>
    </div>
  );
}
