import { useEffect, useState, type ReactNode } from "react";
import { Button } from "./button";
import { Modal } from "./dialog";
import { Input } from "./input";

/**
 * A confirmation dialog. With `requireText` the confirm button stays disabled until that exact text is typed
 * (used for destructive actions such as deleting a service). Give a list to ask for several phrases, each in its own field
 * (deleting a store asks for its name and "delete my blob"). `onConfirm` may return a promise.
 */
export function ConfirmDialog({ open, onOpenChange, title, description, confirmLabel = "Confirm", tone = "default", requireText, onConfirm }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; description?: ReactNode; confirmLabel?: string; tone?: "default" | "danger"; requireText?: string | string[]; onConfirm: () => void | Promise<unknown> }) {
  const phrases = requireText === undefined ? [] : Array.isArray(requireText) ? requireText : [requireText];
  const [typed, setTyped] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  useEffect(() => {
    if (open) {
      setTyped([]);
      setError(undefined);
    }
  }, [open]);
  const ok = phrases.every((p, i) => typed[i] === p);

  async function confirm() {
    setBusy(true);
    setError(undefined);
    try {
      await onConfirm();
      onOpenChange(false);
    } catch (e) {
      // The dialog stays open and says why (an API problem's detail, when it has one).
      const detail = (e as { detail?: unknown })?.detail;
      setError(typeof detail === "string" ? detail : e instanceof Error ? e.message : "Something went wrong.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      description={description}
      className="w-[min(440px,calc(100vw-32px))]"
      footer={
        <>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button variant={tone === "danger" ? "danger" : "primary"} disabled={!ok || busy} onClick={() => void confirm()}>{confirmLabel}</Button>
        </>
      }
    >
      {phrases.map((p, i) => (
        <div key={p} className="mb-3">
          <label className="mb-1.5 block text-muted">
            Type <span className="font-mono text-fg">{p}</span> to continue
          </label>
          <Input aria-label={`Type ${p} to confirm`} value={typed[i] ?? ""} onChange={(e) => setTyped(phrases.map((_, j) => (j === i ? e.target.value : (typed[j] ?? ""))))} className="font-mono" />
        </div>
      ))}
      {error && <div role="alert" className="mt-1 rounded-md bg-red/10 p-3 text-red">{error}</div>}
    </Modal>
  );
}

/** A dialog that only informs: a title, some text, and one OK button. */
export function InfoDialog({ open, onOpenChange, title, children }: { open: boolean; onOpenChange: (o: boolean) => void; title: string; children: ReactNode }) {
  return <Modal open={open} onOpenChange={onOpenChange} title={title} description={children} className="w-[min(440px,calc(100vw-32px))]" footer={<Button onClick={() => onOpenChange(false)}>OK</Button>} />;
}
