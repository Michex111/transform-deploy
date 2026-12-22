import { Dialog } from "radix-ui";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

/**
 * The centred dialog. It never grows past the screen: the title and the footer stay put and the body scrolls, so the
 * actions are always reachable.
 */
export function Modal({ open, onOpenChange, title, description, children, footer, className }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description?: ReactNode; children?: ReactNode; footer?: ReactNode; /** Width, e.g. `w-[min(440px,calc(100vw-32px))]`. */ className?: string }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className={cn("td-dialog fixed left-1/2 top-[10vh] z-50 flex max-h-[calc(90vh-16px)] w-[min(520px,calc(100vw-32px))] -translate-x-1/2 flex-col rounded-lg bg-surface shadow-popover outline-none", className)}>
          <div className="shrink-0 px-6 pt-6">
            <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
            {description ? <Dialog.Description asChild><div className="mt-2 text-muted">{description}</div></Dialog.Description> : <Dialog.Description className="sr-only">{title}</Dialog.Description>}
          </div>
          <div className={cn("min-h-0 flex-1 overflow-y-auto px-6 pt-1", footer ? "pb-1" : "pb-6", children ? "mt-3" : "")}>{children}</div>
          {footer && <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 px-6 pb-6 pt-4">{footer}</div>}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
