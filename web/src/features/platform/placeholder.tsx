import { useMatches } from "@tanstack/react-router";
import { Hammer } from "lucide-react";
import { EmptyState } from "@/components/app/empty-state";
import { PageHeader } from "@/components/app/page-header";

/**
 * Stands in for a platform page until its phase lands (see PLATFORM_PLAN.md). The sidebar row, the route and the top-bar
 * crumb already work, so a later phase only replaces this component.
 */
export function PlaceholderPage() {
  const sd = useMatches({ select: (ms) => ms[ms.length - 1]?.staticData });
  const title = (Array.isArray(sd?.crumb) ? sd.crumb[sd.crumb.length - 1] : undefined) ?? sd?.title ?? "Coming soon";
  return (
    <div>
      <PageHeader title={title} />
      <div className="rounded-md bg-surface shadow-card">
        <EmptyState icon={<Hammer strokeWidth={1.5} />} title="Coming soon">This page is not built yet. It is planned in PLATFORM_PLAN.md.</EmptyState>
      </div>
    </div>
  );
}
