import { Lock } from "lucide-react";
import { useParams, useRouter } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Role } from "@/api/types";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";
import { atLeast, useRole } from "@/lib/roles";

/** The page for a role that may not see it. Nothing inside renders, so nothing asks the API for what it would refuse. */
export function NeedsRole({ org, min, children }: { org: string; min: Role; children: ReactNode }) {
  const role = useRole(org);
  if (!role) return null;
  if (!atLeast(role, min)) return <EmptyState icon={<Lock strokeWidth={1.5} />} title={`This needs the ${min} role`}>Ask an owner to change your role on the Members page.</EmptyState>;
  return <>{children}</>;
}

/** The frame of a team-settings page: the org from the URL, a title, a role gate. */
export function TeamPage({ title, description, min = "admin", actions, children }: { title: string; description: string; min?: Role; actions?: ReactNode; children: (c: { org: string; owner: boolean; admin: boolean }) => ReactNode }) {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const role = useRole(org);
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <PageHeader title={title} description={description} actions={atLeast(role, min) ? actions : undefined} />
      <NeedsRole org={org} min={min}>{children({ org, owner: atLeast(role, "owner"), admin: atLeast(role, "admin") })}</NeedsRole>
    </div>
  );
}

/** Go where an API answer says to: a path inside the app, or a page of the payment provider. */
export function useGoto() {
  const router = useRouter();
  return (url: string) => (url.startsWith("/") ? router.history.push(url) : void window.location.assign(url));
}
