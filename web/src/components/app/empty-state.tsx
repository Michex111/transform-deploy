import type { ReactNode } from "react";

/** Ringed 40px icon tile, a 14/600 title, a muted body, then at most one action. */
export function EmptyState({ icon, title, children, action }: { icon: ReactNode; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-6 py-14 text-center">
      <div className="mb-4 flex size-10 items-center justify-center rounded-md bg-surface shadow-card [&_svg]:size-5 [&_svg]:text-muted">{icon}</div>
      <h2 className="font-semibold">{title}</h2>
      {children && <p className="mt-1 max-w-md text-muted">{children}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}
