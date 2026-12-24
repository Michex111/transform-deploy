import type { ReactNode } from "react";

/** A label over a value, as in the deployment and service detail cards. */
export function KV({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <div className="text-muted">{label}</div>
      <div className="mt-1 font-medium">{children}</div>
    </div>
  );
}
