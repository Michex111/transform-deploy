import { Check, ChevronsUpDown } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "./button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "./menu";

export interface Option<T extends string> {
  value: T;
  label: string;
  hint?: string;
}

/** A button that opens a menu of options; the chosen one shows a check. */
export function Select<T extends string>({ value, onChange, options, icon, label, className }: { value: T | undefined; onChange: (v: T) => void; options: Option<T>[]; icon?: ReactNode; label: string; className?: string }) {
  const cur = options.find((o) => o.value === value);
  return (
    <Menu>
      <MenuTrigger asChild>
        <Button variant="secondary" aria-label={label} className={className ?? "min-w-40 justify-between"}>
          <span className="flex items-center gap-2 truncate">
            {icon}
            {cur?.label ?? "Select"}
          </span>
          <ChevronsUpDown className="text-muted" strokeWidth={1.5} />
        </Button>
      </MenuTrigger>
      <MenuContent align="start" className="max-h-80 overflow-auto">
        {options.map((o) => (
          <MenuItem key={o.value} onSelect={() => onChange(o.value)}>
            <span className="flex flex-col">
              <span>{o.label}</span>
              {o.hint && <span className="text-xs text-muted">{o.hint}</span>}
            </span>
            {o.value === value && <Check strokeWidth={1.5} />}
          </MenuItem>
        ))}
      </MenuContent>
    </Menu>
  );
}
