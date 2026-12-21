import { Toaster as Sonner } from "sonner";

export { toast } from "sonner";

/** Toasts themed from the design tokens so they follow dark and light. */
export function Toaster() {
  return (
    <Sonner
      position="bottom-right"
      style={{ "--normal-bg": "var(--ds-bg-100)", "--normal-text": "var(--ds-gray-1000)", "--normal-border": "var(--ds-alpha-400)", "--border-radius": "8px" } as React.CSSProperties}
      toastOptions={{ classNames: { toast: "!shadow-popover", description: "!text-muted" } }}
    />
  );
}
