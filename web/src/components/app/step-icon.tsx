import { CheckCircle2, Clock, XCircle } from "lucide-react";

/** Right-hand status icon of a deployment step: blue check (done), red x (failed), clock (waiting or running). */
export function StepIcon({ state }: { state: "done" | "failed" | "pending" | "running" }) {
  if (state === "done") return <CheckCircle2 className="size-5 fill-blue text-bg" strokeWidth={1.5} aria-label="Succeeded" />;
  if (state === "failed") return <XCircle className="size-5 fill-red text-bg" strokeWidth={1.5} aria-label="Failed" />;
  return <Clock className={state === "running" ? "size-5 animate-pulse text-amber" : "size-5 text-faint"} strokeWidth={1.5} aria-label={state === "running" ? "Running" : "Waiting"} />;
}
