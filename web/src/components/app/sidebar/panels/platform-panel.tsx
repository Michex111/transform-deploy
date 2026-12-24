import { useParams } from "@tanstack/react-router";
import { ArrowUpRight, ChevronRight } from "lucide-react";
import { cn } from "@/lib/cn";
import { useServiceType } from "@/lib/service-type";
import { NavLink } from "../../nav-link";
import type { PanelId } from "../nav";
import { PanelHeader } from "../panel";
import { PLATFORM_PANELS, panelRows } from "../platform";

const rowCls = "flex h-9 items-center rounded-md pl-2.5 pr-2 tracking-[var(--tracking-ui)] hover:bg-hover";

/**
 * A panel that is a list of pages: text-only 36px rows, muted section headings, ↗ rows for outside links, and rows that
 * open a nested panel (`onOpen`). The rows come from PLATFORM_PANELS.
 */
export function PlatformPanel({ id, onBack, onOpen }: { id: PanelId; onBack: () => void; onOpen?: (p: PanelId) => void }) {
  const { org = "", projectId, se, sid } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; sid?: string };
  const type = useServiceType(org, projectId, se);
  const spec = PLATFORM_PANELS[id];
  if (!spec) return null;
  const rows = panelRows(spec, { org, projectId, se, sid }, type);
  return (
    <div>
      <PanelHeader title={spec.title} onBack={onBack} />
      {rows.map((r, i) => {
        if (r.kind === "heading") return <div key={`h${i}`} className="px-2.5 pb-1 pt-4 text-xs text-muted">{r.label}</div>;
        if (r.kind === "external")
          return (
            <a key={r.href} href={r.href} target="_blank" rel="noreferrer" className={cn(rowCls, "justify-between")}>
              {r.label}
              <ArrowUpRight className="size-4 text-muted" strokeWidth={1.5} />
            </a>
          );
        if (r.kind === "panel")
          return (
            <button key={r.panel} onClick={() => onOpen?.(r.panel)} className={cn(rowCls, "w-full justify-between text-left")}>
              {r.label}
              <ChevronRight className="size-4 text-muted" strokeWidth={1.5} />
            </button>
          );
        return (
          <NavLink key={r.href} href={r.href} exact={r.exact} className={cn(rowCls, "data-[active]:bg-active data-[active]:font-medium")}>
            {r.label}
          </NavLink>
        );
      })}
    </div>
  );
}
