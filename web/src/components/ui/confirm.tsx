import { Dialog } from "radix-ui";
import { useEffect, useState, type ReactNode } from "react";
import { Button } from "./button";
import { Input } from "./input";

/**
 * A confirmation dialog. With `requireText` the confirm button stays disabled until that exact text is typed
 * (used for destructive actions such as deleting a service). `onConfirm` may return a promise.
 */
export function ConfirmDialog({ open, onOpenChange, title, description, confirmLabel = "Confirm", tone = "default", requireText, onConfirm }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description?: ReactNode; confirmLabel?: string; tone?: "default" | "danger"; requireText?: string; onConfirm: () => void | Promise<unknown> }) {
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) setTyped("");
  }, [open]);
  const ok = !requireText || typed === requireText;

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content className="fixed left-1/2 top-[22vh] z-50 w-[min(440px,calc(100vw-32px))] -translate-x-1/2 rounded-lg bg-surface p-6 shadow-popover outline-none">
          <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
          {description && <Dialog.Description className="mt-2 text-muted">{description}</Dialog.Description>}
          {requireText && (
            <div className="mt-4">
              <label className="mb-1.5 block text-muted">
                Type <span className="font-mono text-fg">{requireText}</span> to continue
              </label>
              <Input aria-label={`Type ${requireText} to confirm`} value={typed} onChange={(e) => setTyped(e.target.value)} className="font-mono" />
            </div>
          )}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button>
            <Button
              variant={tone === "danger" ? "danger" : "primary"}
              disabled={!ok || busy}
              onClick={async () => {
                setBusy(true);
                try {
                  await onConfirm();
                  onOpenChange(false);
                } finally {
                  setBusy(false);
                }
              }}
            >
              {confirmLabel}
            </Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
