import { useParams, useSearch } from "@tanstack/react-router";
import { CHARTS, GROUPS, type MetricsSearch } from "@/lib/metrics";
import { paths } from "@/lib/paths";
import { NavLink } from "../../nav-link";
import { PanelHeader } from "../panel";

const row = "flex h-9 items-center rounded-md pl-2.5 pr-2 tracking-[var(--tracking-ui)] hover:bg-hover data-[active]:bg-active data-[active]:font-medium";

/** Metrics sections: Overview, then the charts grouped (Compute, Traffic, Latency, Network). The range and instance carry over. */
export function MetricsPanel({ onBack }: { onBack: () => void }) {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const s = useSearch({ strict: false }) as MetricsSearch;
  const q = new URLSearchParams();
  if (s.range) q.set("range", s.range);
  if (s.instance !== undefined) q.set("instance", String(s.instance));
  const tail = q.size ? `?${q}` : "";
  return (
    <div>
      <PanelHeader title="Metrics" onBack={onBack} />
      <NavLink href={`${paths.metrics(org, projectId, se)}${tail}`} exact className={row}>Overview</NavLink>
      {GROUPS.map((g) => (
        <div key={g} className="mt-4">
          <div className="mb-1 flex h-7 items-center pl-2.5 text-muted">{g}</div>
          {CHARTS.filter((c) => c.group === g).map((c) => (
            <NavLink key={c.id} href={`${paths.metricsChart(org, projectId, se, c.id)}${tail}`} className={row}>{c.title}</NavLink>
          ))}
        </div>
      ))}
    </div>
  );
}
