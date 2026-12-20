import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { rangeGates, usePlatformLimits } from "@/api/platform";
import { UnderlineTabs } from "@/components/ui/tabs";
import { useUrlRange } from "@/components/app/time-range";
import { Button } from "@/components/ui/button";
import { Sheet } from "@/components/ui/sheet";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import { useSetSearch } from "@/lib/search";

/** Where a CDN page is, what the plan includes and whether the viewer may change things. */
export function useCdn() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const router = useRouter();
  const role = useRole(org);
  const limits = usePlatformLimits(org).data?.limits;
  const range = useUrlRange("12h");
  const base = paths.serviceArea(org, projectId, se, "cdn");
  return {
    org, projectId, se, search, set, router, base, range, limits, gates: rangeGates(limits),
    canEdit: atLeast(role, "developer"),
    /** Observability's page for the same service, for the ↗ links on the overview cards. */
    obs: (page: string) => paths.serviceArea(org, projectId, se, "observability", page),
    go: (sub: string) => void router.history.push(`${base}${sub ? `/${sub}` : ""}`),
  };
}
export type Cdn = ReturnType<typeof useCdn>;

/** Tabs that are pages: the active one comes from the URL, a click goes to the other. */
export function RouteTabs({ cdn, label, tabs, active }: { cdn: Cdn; label: string; tabs: { value: string; label: string; sub: string }[]; active: string }) {
  return <UnderlineTabs label={label} value={active} onChange={(v) => cdn.go(tabs.find((t) => t.value === v)!.sub)} tabs={tabs.map((t) => ({ value: t.value, label: t.label }))} />;
}

/** The stages a request passes through, as a rail of numbered steps in a sheet. */
export function OrderSheet({ open, onOpenChange, title, description, stages }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description: ReactNode; stages: readonly { id: string; label: string; hint: string }[] }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={title} description={description} footer={<Button variant="secondary" onClick={() => onOpenChange(false)}>Close</Button>}>
      <ol className="relative my-2">
        {stages.map((s, i) => (
          <li key={s.id} className="relative flex gap-4 pb-6 last:pb-0">
            {i < stages.length - 1 && <span aria-hidden className="absolute bottom-0 left-[13px] top-8 w-px bg-line" />}
            <span aria-hidden className="relative z-10 flex size-7 shrink-0 items-center justify-center rounded-full bg-bg text-[13px] shadow-[0_0_0_1px_var(--ds-alpha-400)]">{i + 1}</span>
            <div>
              <div className="font-medium">{s.label}</div>
              <div className="mt-0.5 text-muted">{s.hint}</div>
            </div>
          </li>
        ))}
      </ol>
    </Sheet>
  );
}

export const pct = (x: number) => `${(x * 100).toFixed(x > 0 && x < 0.1 ? 1 : 0)}%`;
