import { Sparkles, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";

/**
 * "Upgrade to … to get …": a sparkle, text with a bold lead-in, a light button and ×. Shown only for features the plan
 * does not include. With `dismissKey` the × is remembered in this browser.
 */
export function UpsellBanner({ children, actionLabel = "Upgrade", onAction, dismissKey }: { children: ReactNode; actionLabel?: string; onAction?: () => void; dismissKey?: string }) {
  const k = dismissKey ? `upsell:${dismissKey}` : undefined;
  const [gone, setGone] = useState(() => (k ? localStorage.getItem(k) === "1" : false));
  if (gone) return null;
  return (
    <div role="note" className="flex items-center gap-3 rounded-md bg-surface px-4 py-3 shadow-card">
      <Sparkles aria-hidden className="size-4 shrink-0 text-muted" strokeWidth={1.5} />
      <div className="min-w-0 flex-1">{children}</div>
      {onAction && <Button variant="primary" onClick={onAction}>{actionLabel}</Button>}
      {k && (
        <Button variant="ghost" size="icon" aria-label="Dismiss banner" onClick={() => { localStorage.setItem(k, "1"); setGone(true); }}><X strokeWidth={1.5} /></Button>
      )}
    </div>
  );
}
