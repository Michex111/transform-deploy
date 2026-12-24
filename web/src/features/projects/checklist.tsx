import { CheckCircle2, Circle } from "lucide-react";
import { useProjectProtection, useProtection } from "@/api/billing";
import { useFwState } from "@/api/firewall";
import { useAlerts } from "@/api/observability";
import { useWebConfig } from "@/api/web-stats";
import { NavLink } from "@/components/app/nav-link";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";
import type { ProjectSummary } from "./use-summaries";

interface Item {
  label: string;
  done: boolean;
  href: string;
}

/** What a project still lacks for production. Only what can be told for this person is listed. */
function useChecklist(org: string, s: ProjectSummary): Item[] {
  const admin = atLeast(useRole(org), "admin");
  const se = s.prod?.id ?? "";
  const pid = s.project.id;
  const protection = useProjectProtection(org, pid, admin).data;
  const team = useProtection(admin ? org : "").data;
  const alerts = useAlerts(org).data;
  const analytics = useWebConfig("analytics", org, se).data;
  const firewall = useFwState(org, se).data;
  if (!se) return [];
  const items: (Item | false)[] = [
    s.customDomain !== undefined && { label: "Add a custom domain", done: s.customDomain, href: paths.domains(org, pid, se) },
    !!protection && !!team && { label: "Protect previews", done: protection.mode === "inherit" ? team.mode !== "off" : protection.mode !== "off", href: paths.projectSettings(org, pid) },
    !!alerts && { label: "Create an alert", done: alerts.some((a) => a.enabled && (!a.query.service_env || s.envs.some((e) => e.id === a.query.service_env))), href: paths.serviceArea(org, pid, se, "observability", "alerts") },
    !!analytics && { label: "Enable Web Analytics", done: analytics.enabled, href: paths.serviceArea(org, pid, se, "analytics") },
    !!firewall && { label: "Add a firewall rule", done: firewall.live.rules.length + firewall.live.ip_blocks.length > 0, href: paths.serviceArea(org, pid, se, "firewall", "rules") },
  ];
  return items.filter((x): x is Item => !!x);
}

function Ring({ done, total }: { done: number; total: number }) {
  const c = 2 * Math.PI * 8;
  return (
    <svg viewBox="0 0 20 20" aria-hidden className="size-5 -rotate-90">
      <circle cx="10" cy="10" r="8" fill="none" strokeWidth="2.5" className="stroke-[var(--ds-alpha-400)]" />
      <circle cx="10" cy="10" r="8" fill="none" strokeWidth="2.5" strokeDasharray={`${(done / total) * c} ${c}`} className={done === total ? "stroke-[var(--ds-teal-700)]" : "stroke-[var(--ds-blue-700)]"} />
    </svg>
  );
}

export function ChecklistRing({ org, s }: { org: string; s: ProjectSummary }) {
  const items = useChecklist(org, s);
  if (!items.length) return null;
  const done = items.filter((i) => i.done).length;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button aria-label={`Production checklist: ${done} of ${items.length} done`} className="relative flex size-8 items-center justify-center rounded-md hover:bg-hover">
          <Ring done={done} total={items.length} />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 p-1.5" aria-label="Production checklist">
        <div className="px-2 py-1.5 font-medium">Production checklist <span className="num text-muted">{done}/{items.length}</span></div>
        <ul>
          {items.map((i) => (
            <li key={i.label}>
              <NavLink href={i.href} className="flex h-9 items-center gap-2 rounded-md px-2 hover:bg-hover">
                {i.done ? <CheckCircle2 className="size-4 text-teal" strokeWidth={1.5} aria-label="Done" /> : <Circle className="size-4 text-faint" strokeWidth={1.5} aria-label="Not done" />}
                <span className={i.done ? "text-muted line-through" : undefined}>{i.label}</span>
              </NavLink>
            </li>
          ))}
        </ul>
      </PopoverContent>
    </Popover>
  );
}
