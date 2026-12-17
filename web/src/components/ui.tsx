import type { ReactNode } from "react";
import { ApiError } from "../api/client";

export function Loading({ what = "Loading" }: { what?: string }) {
  return (
    <p className="muted" role="status">
      {what}…
    </p>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="empty">{children}</p>;
}

/** A failed request, in words. A refused plan gets the upgrade hint the server sent. */
export function ProblemBanner({ error }: { error: unknown }) {
  if (!error) return null;
  const e = error instanceof ApiError ? error : null;
  const text = e ? e.message : "Something went wrong.";
  return (
    <div className="banner error" role="alert">
      {e?.isPlanRequired ? <strong>Upgrade needed. </strong> : null}
      {text}
      {e?.extra.fields?.map((f) => (
        <div key={f.field}>
          {f.field}: {f.message}
        </div>
      ))}
    </div>
  );
}

const tones: Record<string, string> = {
  succeeded: "good",
  online: "good",
  active: "good",
  resolved: "good",
  failed: "bad",
  offline: "bad",
  disabled: "bad",
  canceled: "warn",
  skipped: "muted",
  superseded: "muted",
  orphaned: "warn",
  pending: "info",
  in_progress: "info",
  resolving: "info",
  received: "info",
};

export function StatusBadge({ status }: { status: string }) {
  return <span className={`badge ${tones[status] ?? "muted"}`}>{status.replace("_", " ")}</span>;
}
