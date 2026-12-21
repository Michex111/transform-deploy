import { Filter, Search } from "lucide-react";
import type { Deployment } from "@/api/types";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { TRIGGER_LABEL } from "@/lib/status";

export const STATUS_FACETS: { value: Deployment["status"]; label: string; dot: string }[] = [
  { value: "succeeded", label: "Ready", dot: "var(--ds-teal-700)" },
  { value: "in_progress", label: "Building", dot: "var(--ds-amber-700)" },
  { value: "pending", label: "Queued", dot: "var(--ds-gray-600)" },
  { value: "failed", label: "Error", dot: "var(--ds-red-700)" },
  { value: "canceled", label: "Canceled", dot: "var(--ds-gray-600)" },
  { value: "superseded", label: "Superseded", dot: "var(--ds-gray-600)" },
  { value: "skipped", label: "Skipped", dot: "var(--ds-gray-600)" },
];
export const TRIGGER_FACETS = (Object.keys(TRIGGER_LABEL) as Deployment["trigger"][]).map((value) => ({ value, label: TRIGGER_LABEL[value] }));

/**
 * "Add Filter": status and trigger as checkbox lists (counts are of the loaded deployments), and a commit search that
 * matches a SHA or a message. Everything lives in the URL, so a filtered list can be shared.
 */
export function FilterPopover({ rows, status, trigger, q, onChange }: { rows: Deployment[]; status: string[]; trigger: string[]; q: string; onChange: (patch: { status?: string[]; trigger?: string[]; q?: string }) => void }) {
  const toggle = (list: string[], v: string) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="secondary" className="rounded-full"><Filter strokeWidth={1.5} /> Add Filter</Button>
      </PopoverTrigger>
      <PopoverContent className="max-h-[70vh] w-72 space-y-4 overflow-auto p-3">
        <div>
          <div className="mb-2 font-medium">Commit</div>
          <Input aria-label="Search commits" placeholder="SHA or message…" left={<Search strokeWidth={1.5} />} value={q} onChange={(e) => onChange({ q: e.target.value })} />
        </div>
        <div>
          <div className="mb-2 font-medium">Status</div>
          <CheckboxList label="Status" selected={status} onToggle={(v) => onChange({ status: toggle(status, v) })} items={STATUS_FACETS.map((f) => ({ ...f, count: rows.filter((d) => d.status === f.value).length }))} />
        </div>
        <div>
          <div className="mb-2 font-medium">Trigger</div>
          <CheckboxList label="Trigger" selected={trigger} onToggle={(v) => onChange({ trigger: toggle(trigger, v) })} items={TRIGGER_FACETS.map((f) => ({ ...f, count: rows.filter((d) => d.trigger === f.value).length }))} />
        </div>
      </PopoverContent>
    </Popover>
  );
}
