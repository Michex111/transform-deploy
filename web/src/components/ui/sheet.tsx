import { X } from "lucide-react";
import { Dialog } from "radix-ui";
import type { ReactNode } from "react";
import { Button } from "./button";

/** A right-hand sheet for create and config forms: title with ×, scrolling body, footer for Cancel / Save. */
export function Sheet({ open, onOpenChange, title, description, children, footer }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description?: ReactNode; children: ReactNode; footer?: ReactNode }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className="td-sheet fixed inset-y-0 right-0 z-50 flex w-[min(640px,100vw)] flex-col bg-bg shadow-popover outline-none sm:inset-y-3 sm:right-3 sm:rounded-lg">
          <div className="flex items-start justify-between gap-4 px-6 pb-3 pt-5">
            <div>
              <Dialog.Title className="text-xl font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
              {description && <Dialog.Description className="mt-1 text-muted">{description}</Dialog.Description>}
            </div>
            <Dialog.Close asChild>
              <Button variant="ghost" size="icon" aria-label="Close"><X strokeWidth={1.5} /></Button>
            </Dialog.Close>
          </div>
          <div className="min-h-0 flex-1 overflow-auto px-6 py-2">{children}</div>
          {footer && <div className="flex items-center justify-between gap-3 border-t border-line px-6 py-4">{footer}</div>}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
