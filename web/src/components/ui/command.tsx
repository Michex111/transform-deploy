import { Command as Cmdk } from "cmdk";
import { Dialog, VisuallyHidden } from "radix-ui";
import type { ReactNode } from "react";
import { Kbd } from "./kbd";
import { Search } from "lucide-react";

export interface CommandEntry {
  id: string;
  title: string;
  subtitle?: string;
  icon: ReactNode;
  run: () => void;
}

/** The "Find" palette: input with an Esc chip, then two-line result rows (title, muted path). */
export function CommandMenu({ open, onOpenChange, entries }: { open: boolean; onOpenChange: (o: boolean) => void; entries: CommandEntry[] }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/40" />
        <Dialog.Content className="td-dialog fixed left-1/2 top-[18vh] z-50 w-[min(480px,calc(100vw-32px))] -translate-x-1/2 overflow-hidden rounded-lg bg-surface shadow-popover outline-none">
          <VisuallyHidden.Root>
            <Dialog.Title>Find</Dialog.Title>
            <Dialog.Description>Jump to a page or project</Dialog.Description>
          </VisuallyHidden.Root>
          <Cmdk label="Find" loop>
            <div className="flex h-12 items-center gap-3 border-b border-line px-4">
              <Search className="size-4 text-muted" strokeWidth={1.5} />
              <Cmdk.Input autoFocus placeholder="Find" className="flex-1 bg-transparent text-base outline-none focus-visible:outline-none placeholder:text-faint" />
              <Kbd>Esc</Kbd>
            </div>
            <Cmdk.List className="max-h-80 overflow-auto p-1.5">
              <Cmdk.Empty className="px-3 py-6 text-center text-muted">Nothing matches</Cmdk.Empty>
              {entries.map((e) => (
                <Cmdk.Item
                  key={e.id}
                  value={`${e.title} ${e.subtitle ?? ""}`}
                  onSelect={() => {
                    onOpenChange(false);
                    e.run();
                  }}
                  className="flex cursor-pointer items-center gap-3 rounded-md px-2 py-2 data-[selected=true]:bg-active [&_svg]:size-4 [&_svg]:text-muted"
                >
                  {e.icon}
                  <span className="flex flex-col leading-5">
                    <span className="font-medium">{e.title}</span>
                    {e.subtitle && <span className="text-muted">{e.subtitle}</span>}
                  </span>
                </Cmdk.Item>
              ))}
            </Cmdk.List>
          </Cmdk>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
