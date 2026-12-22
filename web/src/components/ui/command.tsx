import { Command as Cmdk } from "cmdk";
import { Dialog, VisuallyHidden } from "radix-ui";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Kbd } from "./kbd";
import { Search } from "lucide-react";

export interface CommandEntry {
  id: string;
  title: string;
  subtitle?: string;
  icon: ReactNode;
  run: () => void;
  /** The heading the entry is listed under. Entries without one come first, unheaded. */
  group?: string;
  /** Extra words the entry answers to. */
  keywords?: string;
  /** Left out of the list until something is typed (there are too many to browse). */
  searchOnly?: boolean;
}

/** Every typed word has to appear; a title that starts with the text ranks first, then words in the title. */
export function score(e: CommandEntry, query: string): number {
  const q = query.trim().toLowerCase();
  if (!q) return e.searchOnly ? 0 : 1;
  const title = e.title.toLowerCase();
  const rest = `${e.subtitle ?? ""} ${e.keywords ?? ""}`.toLowerCase();
  let s = 0;
  for (const word of q.split(/\s+/)) {
    if (title.includes(word)) s += 2;
    else if (rest.includes(word)) s += 1;
    else return 0;
  }
  return title.startsWith(q) ? s + 10 : s;
}

/** The "Find" palette: input with an Esc chip, then two-line result rows (title, muted path) under group headings. */
export function CommandMenu({ open, onOpenChange, entries }: { open: boolean; onOpenChange: (o: boolean) => void; entries: CommandEntry[] }) {
  const [query, setQuery] = useState("");
  useEffect(() => {
    if (!open) setQuery("");
  }, [open]);
  // Groups keep their order while browsing; while searching, the group holding the best match leads.
  const groups = useMemo(() => {
    const by = new Map<string, { e: CommandEntry; s: number }[]>();
    for (const e of entries) {
      const s = score(e, query);
      if (!s) continue;
      const g = e.group ?? "";
      by.set(g, [...(by.get(g) ?? []), { e, s }]);
    }
    const list = [...by].map(([name, items]) => ({ name, items: query.trim() ? [...items].sort((a, b) => b.s - a.s).slice(0, 12) : items }));
    if (query.trim()) list.sort((a, b) => b.items[0]!.s - a.items[0]!.s);
    return list;
  }, [entries, query]);

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/40" />
        <Dialog.Content className="td-dialog fixed left-1/2 top-[14vh] z-50 w-[min(520px,calc(100vw-32px))] -translate-x-1/2 overflow-hidden rounded-lg bg-surface shadow-popover outline-none">
          <VisuallyHidden.Root>
            <Dialog.Title>Find</Dialog.Title>
            <Dialog.Description>Jump to a page, project or setting</Dialog.Description>
          </VisuallyHidden.Root>
          <Cmdk label="Find" loop shouldFilter={false}>
            <div className="flex h-12 items-center gap-3 border-b border-line px-4">
              <Search className="size-4 text-muted" strokeWidth={1.5} />
              <Cmdk.Input autoFocus placeholder="Find" value={query} onValueChange={setQuery} className="flex-1 bg-transparent text-base outline-none focus-visible:outline-none placeholder:text-faint" />
              <Kbd>Esc</Kbd>
            </div>
            <Cmdk.List className="max-h-[min(24rem,calc(84vh-64px))] overflow-auto p-1.5">
              <Cmdk.Empty className="px-3 py-6 text-center text-muted">Nothing matches</Cmdk.Empty>
              {groups.map((g) => (
                <Cmdk.Group key={g.name} heading={g.name || undefined} className="[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:text-muted">
                  {g.items.map(({ e }) => (
                    <Cmdk.Item
                      key={e.id}
                      value={e.id}
                      onSelect={() => {
                        onOpenChange(false);
                        e.run();
                      }}
                      className="flex cursor-pointer items-center gap-3 rounded-md px-2 py-2 data-[selected=true]:bg-active [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted"
                    >
                      {e.icon}
                      <span className="flex min-w-0 flex-col leading-5">
                        <span className="truncate font-medium">{e.title}</span>
                        {e.subtitle && <span className="truncate text-muted">{e.subtitle}</span>}
                      </span>
                    </Cmdk.Item>
                  ))}
                </Cmdk.Group>
              ))}
            </Cmdk.List>
          </Cmdk>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
