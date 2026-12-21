import { useParams, useRouter, useSearch } from "@tanstack/react-router";
import { Check, ChevronDown, Hammer, ScrollText } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useDeployments, useRuntimeLogs, usePushes } from "@/api/hooks";
import { useInstances } from "@/api/service";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import { filtersSet, hasWindow, logQuery, RANGES, type LogSearch } from "@/lib/logfilters";
import { rowLevel } from "@/lib/logs";
import { paths } from "@/lib/paths";
import { csv, toCsv, useSetSearch } from "@/lib/search";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";
import { PanelHeader } from "../panel";

function Group({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  return (
    <div className="mb-3">
      <button aria-expanded={open} onClick={() => setOpen(!open)} className="mb-2 flex h-8 w-full items-center gap-1.5 text-left font-medium tracking-[var(--tracking-ui)]">
        <ChevronDown className={cn("size-4 text-muted transition-transform", !open && "-rotate-90")} strokeWidth={1.5} />
        {title}
      </button>
      {open && children}
    </div>
  );
}

const LEVELS = [
  { value: "info", label: "Info", dot: "var(--ds-gray-600)" },
  { value: "warn", label: "Warning", dot: "var(--ds-amber-700)" },
  { value: "error", label: "Error", dot: "var(--ds-red-700)" },
];
const STREAMS = [
  { value: "stdout", label: "stdout", dot: "var(--ds-gray-600)" },
  { value: "stderr", label: "stderr", dot: "var(--ds-red-700)" },
  { value: "system", label: "system", dot: "var(--ds-blue-700)" },
];

/** A list where picking a row replaces the pick, and picking the picked row clears it (the API takes one value). */
const one = (cur: string | undefined, v: string) => (cur === v ? undefined : v);

/**
 * The Logs panel. Every filter lives in the URL, so the page and this panel share them: the server narrows by
 * time range, instance and deployment; level and source are applied to the lines that come back.
 */
export function LogsPanel({ onBack }: { onBack: () => void }) {
  const { org = "", projectId = "", se = "", deploymentId } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const search = useSearch({ strict: false }) as LogSearch;
  const set = useSetSearch();
  const router = useRouter();
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const lines = useRuntimeLogs(org, se, logQuery(search, deploymentId)).data ?? [];
  const instances = useInstances(org, se).data?.instances ?? [];
  const deployments = useDeployments(org, se).data ?? [];
  const pushes = usePushes(org, projectId).data;
  const [depQuery, setDepQuery] = useState("");
  const level = csv(search.level);
  const stream = csv(search.stream);

  const toggle = (key: "level" | "stream", cur: string[], v: string) => set({ [key]: toCsv(cur.includes(v) ? cur.filter((x) => x !== v) : [...cur, v]) });
  const count = (f: (l: (typeof lines)[number]) => boolean) => lines.filter(f).length;
  const custom = !search.range && hasWindow(search);
  const buildTarget = deploymentId ?? selected?.current_deployment_id ?? deployments[0]?.id;
  const sha7 = (id: string) => deployments.find((d) => d.id === id)?.sha.slice(0, 7) ?? id;
  const shown = deployments
    .filter((d) => !depQuery || d.sha.includes(depQuery.toLowerCase()) || (pushes?.get(d.push_id ?? "")?.message ?? "").toLowerCase().includes(depQuery.toLowerCase()))
    .slice(0, 8);

  return (
    <div>
      <PanelHeader title="Logs" onBack={onBack} />

      <Menu>
        <MenuTrigger asChild>
          <button aria-label="Data source" className="mb-4 flex h-10 w-full items-center gap-2 rounded-md bg-surface px-3 text-left shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover">
            <ScrollText className="size-4 text-muted" strokeWidth={1.5} />
            <span className="flex-1 font-medium">Runtime logs</span>
            <ChevronDown className="size-4 text-muted" strokeWidth={1.5} />
          </button>
        </MenuTrigger>
        <MenuContent align="start" className="w-64">
          <MenuItem><span className="flex w-full items-start gap-2"><ScrollText className="mt-0.5 size-4" strokeWidth={1.5} /><span className="flex-1"><span className="block font-medium">Runtime logs</span><span className="block text-muted">What the service writes</span></span><Check className="mt-0.5 size-4" strokeWidth={1.5} /></span></MenuItem>
          <MenuItem disabled={!buildTarget} onSelect={() => buildTarget && router.history.push(paths.deployment(org, projectId, se, buildTarget))}>
            <span className="flex w-full items-start gap-2"><Hammer className="mt-0.5 size-4" strokeWidth={1.5} /><span className="flex-1"><span className="block font-medium">Build logs</span><span className="block text-muted">The latest deployment's build</span></span></span>
          </MenuItem>
        </MenuContent>
      </Menu>

      <div className="mb-3 flex h-8 items-center justify-between">
        <span className="font-medium tracking-[var(--tracking-ui)]">Filters</span>
        {filtersSet({ ...search, deployment: deploymentId ? undefined : search.deployment }) && (
          <Button size="sm" variant="secondary" onClick={() => set({ level: undefined, stream: undefined, instance: undefined, deployment: undefined, range: undefined, since: undefined, until: undefined })}>Reset</Button>
        )}
      </div>

      <Group title="Time range">
        <CheckboxList
          label="Time range"
          selected={search.range ? [search.range] : custom ? ["custom"] : []}
          onToggle={(v) => (v === "custom" || search.range === v ? set({ range: undefined, since: undefined, until: undefined }) : set({ range: v, since: undefined, until: undefined }))}
          items={[...RANGES.map((r) => ({ value: r.value, label: r.label })), ...(custom ? [{ value: "custom", label: "Custom range" }] : [])]}
        />
      </Group>
      <Group title="Level">
        <CheckboxList label="Level" selected={level} onToggle={(v) => toggle("level", level, v)} items={LEVELS.map((l) => ({ ...l, count: count((x) => rowLevel(x) === l.value) }))} />
      </Group>
      <Group title="Source">
        <CheckboxList label="Source" selected={stream} onToggle={(v) => toggle("stream", stream, v)} items={STREAMS.map((s) => ({ ...s, count: count((x) => (x.stream ?? "stdout") === s.value) }))} />
      </Group>
      {instances.length > 0 && (
        <Group title="Instance">
          <CheckboxList label="Instance" selected={search.instance ? [search.instance] : []} onToggle={(v) => set({ instance: one(search.instance, v) })} items={instances.map((i) => ({ value: String(i.instance), label: `#${i.instance} · ${i.host}`, count: count((x) => x.instance === i.instance) }))} />
        </Group>
      )}
      <Group title="Deployment">
        {deploymentId ? (
          <div className="flex h-9 items-center gap-2 rounded-md bg-surface px-2.5 shadow-[0_0_0_1px_var(--ds-alpha-200)]" aria-label="Deployment (fixed)">
            <span className="flex-1 truncate font-mono text-[13px]">{sha7(deploymentId)}</span>
            <span className="text-muted">Fixed</span>
          </div>
        ) : (
          <div className="space-y-2">
            <Input aria-label="Find deployment" placeholder="SHA or message…" value={depQuery} onChange={(e) => setDepQuery(e.target.value)} />
            <CheckboxList label="Deployment" selected={search.deployment ? [search.deployment] : []} onToggle={(v) => set({ deployment: one(search.deployment, v) })} items={shown.map((d) => ({ value: d.id, label: `${d.sha.slice(0, 7)} ${pushes?.get(d.push_id ?? "")?.message ?? d.trigger}` }))} />
          </div>
        )}
      </Group>
    </div>
  );
}
