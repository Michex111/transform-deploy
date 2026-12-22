import { useSearch } from "@tanstack/react-router";
import { Calendar, Check, ChevronDown, Lock } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Popover, PopoverClose, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useSetSearch } from "@/lib/search";
import { GATE_HEADINGS, TIME_RANGES, rangeAllowed, timeRangeLabel, type RangeGate, type RangeGates } from "@/lib/timerange";

export interface RangeState {
  value: string;
  since?: string;
  until?: string;
  onChange: (v: string) => void;
  onCustom: (since: string, until: string) => void;
}

/** The range kept in the URL (`?range=6h`, or `?range=custom&since=…&until=…`), so a link shares it. The default is not written. */
export function useUrlRange(def = "12h"): RangeState {
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const set = useSetSearch();
  const str = (k: string) => (typeof search[k] === "string" ? (search[k] as string) : undefined);
  return {
    value: str("range") ?? def,
    since: str("since"),
    until: str("until"),
    onChange: (v) => set({ range: v === def ? undefined : v, since: undefined, until: undefined }),
    onCustom: (since, until) => set({ range: "custom", since, until }),
  };
}

const local = (iso?: string) => (iso ? new Date(new Date(iso).getTime() - new Date(iso).getTimezoneOffset() * 60_000).toISOString().slice(0, 16) : "");

/** A calendar button (custom range) joined to a menu of ranges; ranges the plan does not include show locked under a heading. */
export function TimeRange({ value, since, until, onChange, onCustom, gates }: RangeState & { gates?: RangeGates }) {
  const [from, setFrom] = useState(local(since));
  const [to, setTo] = useState(local(until));
  const groups: (RangeGate | undefined)[] = [undefined, "pro", "plus"];
  return (
    <div className="inline-flex">
      <Popover>
        <PopoverTrigger asChild>
          <Button variant="secondary" size="icon" aria-label="Custom range" className="rounded-r-none"><Calendar strokeWidth={1.5} /></Button>
        </PopoverTrigger>
        <PopoverContent className="w-72 p-4">
          <div className="mb-3 font-medium">Custom range</div>
          <label className="mb-1 block text-muted">From</label>
          <Input type="datetime-local" aria-label="From" value={from} onChange={(e) => setFrom(e.target.value)} />
          <label className="mb-1 mt-3 block text-muted">To</label>
          <Input type="datetime-local" aria-label="To" value={to} onChange={(e) => setTo(e.target.value)} />
          <div className="mt-4 flex justify-end">
            <PopoverClose asChild>
              <Button variant="primary" disabled={!from || (!!to && Date.parse(to) <= Date.parse(from))} onClick={() => onCustom(new Date(from).toISOString(), to ? new Date(to).toISOString() : new Date().toISOString())}>Apply</Button>
            </PopoverClose>
          </div>
        </PopoverContent>
      </Popover>
      <Menu>
        <MenuTrigger asChild>
          <Button variant="secondary" aria-label="Time range" className="justify-between rounded-l-none sm:min-w-44">
            {timeRangeLabel(value, since, until)}
            <ChevronDown className="text-muted" strokeWidth={1.5} />
          </Button>
        </MenuTrigger>
        <MenuContent align="end" className="w-56">
          {groups.map((g, gi) => {
            const items = TIME_RANGES.filter((r) => r.gate === g);
            return (
              <div key={g ?? "free"}>
                {gi > 0 && <MenuSeparator />}
                {g && <MenuLabel>{GATE_HEADINGS[g]}</MenuLabel>}
                {items.map((r) => {
                  const ok = rangeAllowed(r, gates);
                  return (
                    <MenuItem key={r.value} disabled={!ok} onSelect={() => onChange(r.value)}>
                      {r.label}
                      {!ok ? <Lock strokeWidth={1.5} /> : r.value === value ? <Check strokeWidth={1.5} /> : null}
                    </MenuItem>
                  );
                })}
              </div>
            );
          })}
        </MenuContent>
      </Menu>
    </div>
  );
}
