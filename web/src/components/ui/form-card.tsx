import type { ReactNode } from "react";
import { Button } from "./button";
import { cn } from "@/lib/cn";

/**
 * A settings card: title, description, field(s), and a footer strip with muted help text on the left and one action on
 * the right. The action is disabled until `action.disabled` is false (i.e. until something changed). `tone` makes it a
 * warning (amber button) or danger (red edge, tinted footer, red button) card.
 */
export function FormCard({ title, description, children, help, action, tone = "default", className }: { title: string; description?: ReactNode; children?: ReactNode; help?: ReactNode; action?: { label: string; onClick: () => void; disabled?: boolean; pending?: boolean }; tone?: "default" | "warning" | "danger"; className?: string }) {
  return (
    <section className={cn("overflow-hidden rounded-md bg-surface", tone === "danger" ? "shadow-[0_0_0_1px_color-mix(in_srgb,var(--ds-red-700)_45%,transparent)]" : "shadow-card", className)}>
      <div className="p-5">
        <h2 className="text-xl font-semibold leading-[26px] tracking-[-0.4px]">{title}</h2>
        {description && <p className="mt-2 text-muted">{description}</p>}
        {children && <div className="mt-4">{children}</div>}
      </div>
      {(help || action) && (
        <div className={cn("flex min-h-[52px] items-center justify-between gap-4 border-t px-5 py-3", tone === "danger" ? "border-[color-mix(in_srgb,var(--ds-red-700)_30%,transparent)] bg-red/10" : "border-line bg-[var(--ds-gray-100)]/40")}>
          <div className="text-muted">{help}</div>
          {action && (
            <Button
              variant={tone === "danger" ? "danger" : tone === "warning" ? "secondary" : "primary"}
              className={tone === "warning" ? "bg-amber text-black hover:bg-amber/90" : undefined}
              disabled={action.disabled || action.pending}
              onClick={action.onClick}
            >
              {action.pending ? "Working…" : action.label}
            </Button>
          )}
        </div>
      )}
    </section>
  );
}
