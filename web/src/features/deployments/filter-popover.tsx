import { Filter, Search } from "lucide-react";
import type { Deployment } from "@/api/types";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { TRIGGER_LABEL } from "@/lib/status";

export const STATUS_FACETS: { value: Deployment["status"]; label: string; dot: string }[] = [
  { value: "succeeded", label: "Ready", dot: "var(--ds-teal-700)" },
  { value: "in_progress", label: "In progress", dot: "var(--ds-amber-700)" },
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
export const SINCE_OPTIONS = [{ value: "", label: "Any time" }, { value: "1", label: "Last 24 hours" }, { value: "7", label: "Last 7 days" }, { value: "30", label: "Last 30 days" }];

export interface FilterPatch {
  status?: string[];
  trigger?: string[];
  branch?: string[];
  author?: string[];
  since?: string;
  q?: string;
}

/** A branch or author list: `values` are what the loaded deployments have, with how many of each. */
function Facet({ title, values, selected, onToggle }: { title: string; values: [string, number][]; selected: string[]; onToggle: (v: string) => void }) {
  if (!values.length) return null;
  return (
    <div>
      <div className="mb-2 font-medium">{title}</div>
      <CheckboxList label={title} selected={selected} onToggle={onToggle} items={values.map(([value, count]) => ({ value, label: value, count }))} />
    </div>
  );
}

export function FilterPopover({ rows, status, trigger, branch, author, since, q, branches, authors, onChange }: { rows: Deployment[]; status: string[]; trigger: string[]; branch: string[]; author: string[]; since: string; q: string; branches: [string, number][]; authors: [string, number][]; onChange: (patch: FilterPatch) => void }) {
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
        <Facet title="Branch" values={branches} selected={branch} onToggle={(v) => onChange({ branch: toggle(branch, v) })} />
        <Facet title="Author" values={authors} selected={author} onToggle={(v) => onChange({ author: toggle(author, v) })} />
        <div>
          <div className="mb-2 font-medium">Date</div>
          <Select label="Date" value={since} onChange={(v) => onChange({ since: v })} options={SINCE_OPTIONS} className="w-full justify-between" />
        </div>
      </PopoverContent>
    </Popover>
  );
}
