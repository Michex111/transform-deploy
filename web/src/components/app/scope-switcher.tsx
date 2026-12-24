import { Check, ChevronsUpDown, Search, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Kbd } from "@/components/ui/kbd";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";

export interface ScopeItem {
  id: string;
  label: string;
  hint?: string;
}

/**
 * A breadcrumb switcher: the current scope with up/down chevrons, a search field with an Esc chip, a checked list, and a
 * `×` that clears the scope (goes one level up).
 */
export function ScopeSwitcher({ icon, label, items, currentId, onSelect, onClear, placeholder }: { icon: ReactNode; label: string; items: ScopeItem[]; currentId?: string; onSelect: (id: string) => void; onClear?: () => void; placeholder: string }) {
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const shown = items.filter((i) => `${i.label} ${i.hint ?? ""}`.toLowerCase().includes(q.toLowerCase()));
  return (
    <div className="flex min-w-0 items-center">
      <Popover open={open} onOpenChange={(o) => { setOpen(o); if (!o) setQ(""); }}>
        <PopoverTrigger asChild>
          <button aria-label={`Switch ${placeholder.toLowerCase()}`} title={label} className="flex h-8 min-w-0 items-center gap-2 rounded-md px-2 hover:bg-hover [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted">
            {icon}
            <span className="min-w-6 max-w-32 truncate font-medium tracking-[var(--tracking-ui)] @3xl:max-w-44">{label}</span>
            <ChevronsUpDown strokeWidth={1.5} />
          </button>
        </PopoverTrigger>
        <PopoverContent className="w-72 p-0">
          <div className="flex h-11 items-center gap-2 border-b border-line px-3">
            <Search className="size-4 text-muted" strokeWidth={1.5} />
            <input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder={placeholder} className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-faint" />
            <Kbd>Esc</Kbd>
          </div>
          <div role="listbox" aria-label={placeholder} className="max-h-64 overflow-auto p-1.5">
            {shown.map((i) => (
              <button
                key={i.id}
                role="option"
                aria-selected={i.id === currentId}
                onClick={() => {
                  setOpen(false);
                  onSelect(i.id);
                }}
                className={cn("flex h-9 w-full items-center justify-between gap-3 rounded-md px-2 text-left hover:bg-active", i.id === currentId && "bg-hover")}
              >
                <span className="truncate">{i.label}</span>
                <span className="flex items-center gap-2 text-xs text-muted">
                  {i.hint}
                  {i.id === currentId && <Check className="size-4 text-fg" strokeWidth={1.5} />}
                </span>
              </button>
            ))}
            {shown.length === 0 && <div className="px-2 py-4 text-center text-muted">No matches</div>}
          </div>
        </PopoverContent>
      </Popover>
      {onClear && (
        <button aria-label={`Clear ${placeholder.toLowerCase()}`} onClick={onClear} className="flex size-6 shrink-0 items-center justify-center rounded-md text-faint hover:bg-hover hover:text-fg">
          <X className="size-3.5" strokeWidth={1.5} />
        </button>
      )}
    </div>
  );
}
