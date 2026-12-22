import { CloudUpload, X } from "lucide-react";
import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/dialog";
import { Avatar } from "./avatar";

export interface StagedChange {
  id: string;
  /** What changed, as a sentence ("You created IP Blocking Rule for host * on IP 203.0.113.7"). */
  text: string;
  /** How long ago, ready to show ("Just now"). */
  at: string;
  by?: string;
}

/**
 * Changes that are saved but not live until published (the firewall). While there are some it shows a "Review Changes (n)"
 * button for the page header, a floating reminder at the bottom right, and a dialog that lists each change with Publish and
 * Discard All Changes. The two handlers may return promises; the dialog closes when they succeed.
 */
export function StagedChanges({ changes, onPublish, onDiscard, canPublish = true, noun = "Firewall" }: { changes: StagedChange[]; onPublish: () => void | Promise<unknown>; onDiscard: () => void | Promise<unknown>; canPublish?: boolean; noun?: string }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dismissedAt, setDismissedAt] = useState(0); // the count the reminder was dismissed at, so a new change shows it again
  const [error, setError] = useState<string>();
  const n = changes.length;
  useEffect(() => {
    if (n === 0) setDismissedAt(0);
  }, [n]);
  if (n === 0) return null;

  const run = async (fn: () => void | Promise<unknown>) => {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
      setOpen(false);
    } catch (e) {
      const d = (e as { detail?: unknown })?.detail;
      setError(typeof d === "string" ? d : e instanceof Error ? e.message : "Something went wrong.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Button variant="secondary" onClick={() => setOpen(true)}>
        <CloudUpload strokeWidth={1.5} /> Review Changes
        <span aria-label={`${n} staged`} className="num inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-blue px-1.5 text-xs font-semibold text-white">{n}</span>
      </Button>
      {dismissedAt !== n && !open && (
        <div role="status" className="fixed bottom-6 right-6 z-40 w-80 rounded-lg bg-surface p-4 shadow-popover">
          <button aria-label="Dismiss" onClick={() => setDismissedAt(n)} className="absolute right-2 top-2 rounded-md p-1 text-muted hover:bg-hover hover:text-fg"><X className="size-4" strokeWidth={1.5} /></button>
          <p className="pr-6">Review changes to publish the updated {noun} configuration to production</p>
          <Button className="mt-3" variant="secondary" onClick={() => setOpen(true)}>Review Changes</Button>
        </div>
      )}
      <Modal
        open={open}
        onOpenChange={setOpen}
        title="Review Change"
        description="The following changes have been staged and are not yet live. Review them below and click publish to apply them to production."
        footer={
          <>
            <Button variant="secondary" className="mr-auto" onClick={() => setOpen(false)}>Cancel</Button>
            <Button variant="secondary" disabled={busy} onClick={() => void run(onDiscard)}>Discard All Changes</Button>
            <Button variant="primary" disabled={busy || !canPublish} title={canPublish ? undefined : "Only admins can publish"} onClick={() => void run(onPublish)}>Publish</Button>
          </>
        }
      >
        <ul className="divide-y divide-line rounded-md shadow-[0_0_0_1px_var(--ds-alpha-400)]">
          {changes.map((c) => (
            <li key={c.id} className="flex items-center gap-3 p-3">
              <Avatar name={c.by ?? "You"} size={24} />
              <span className="min-w-0 flex-1">{c.text}</span>
              <span className="shrink-0 text-muted">{c.at}</span>
            </li>
          ))}
        </ul>
        {error && <div role="alert" className="mt-4 rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </Modal>
    </>
  );
}
