import { ChevronLeft } from "lucide-react";
import type { ReactNode } from "react";

/** Header of a drill-in panel: a back button (to the root list; the URL does not change) and a centered title. */
export function PanelHeader({ title, onBack }: { title: string; onBack: () => void }) {
  return (
    <div className="mb-3 flex h-9 items-center">
      <button aria-label="Back" onClick={onBack} className="flex size-8 items-center justify-center rounded-md text-muted hover:bg-hover hover:text-fg">
        <ChevronLeft className="size-4" strokeWidth={1.5} />
      </button>
      <span className="flex-1 pr-8 text-center font-medium tracking-[var(--tracking-ui)]">{title}</span>
    </div>
  );
}

export function PanelSection({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="mb-4">
      <div className="mb-2 flex h-7 items-center justify-between">
        <span className="font-medium tracking-[var(--tracking-ui)]">{title}</span>
        {action}
      </div>
      {children}
    </div>
  );
}
