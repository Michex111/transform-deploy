import { ChevronRight } from "lucide-react";
import { useState } from "react";
import type { DeploymentTarget } from "@/api/types";
import { Pill } from "@/components/app/pill";
import { cn } from "@/lib/cn";

const DOT: Record<string, string> = { running: "bg-teal", starting: "bg-amber animate-pulse", failed: "bg-red", stopped: "bg-[var(--ds-gray-600)]" };

/** An instance's state: a dot and the word. */
export function TargetStatus({ status }: { status: string }) {
  return <span className="inline-flex items-center gap-2 capitalize"><span aria-hidden className={cn("size-2 rounded-full", DOT[status] ?? "bg-[var(--ds-gray-600)]")} />{status}</span>;
}

/** The "Deploy Targets" step body: each instance with its host and outcome; a failed one can show the container's last output. */
export function TargetList({ targets, waiting }: { targets: DeploymentTarget[]; waiting: boolean }) {
  const [open, setOpen] = useState<number>();
  if (targets.length === 0) return <p className="px-4 py-3 text-muted">{waiting ? "Waiting for the build to finish before instances start." : "This deployment has no instances."}</p>;
  return (
    <ul className="divide-y divide-line">
      {targets.map((t) => (
        <li key={t.instance} className="px-4 py-3">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            <span className="font-mono">#{t.instance}</span>
            <TargetStatus status={t.status} />
            {t.kept && <Pill>Kept</Pill>}
            <span className="ml-auto text-muted">{t.host_name}{t.port ? `:${t.port}` : ""}</span>
          </div>
          {(t.error_code || t.detail) && (
            <div role="alert" className="mt-2 rounded-md bg-red/10 px-3 py-2 text-red"><span className="font-mono">{t.error_code}</span>{t.error_code && t.detail ? " — " : ""}{t.detail}</div>
          )}
          {t.log_tail && (
            <div className="mt-2">
              <button aria-expanded={open === t.instance} onClick={() => setOpen(open === t.instance ? undefined : t.instance)} className="inline-flex items-center gap-1 text-muted hover:text-fg">
                <ChevronRight className={cn("size-4 transition-transform", open === t.instance && "rotate-90")} strokeWidth={1.5} /> Container output
              </button>
              {open === t.instance && <pre className="mt-2 overflow-auto rounded-md bg-[var(--ds-gray-100)] p-3 font-mono text-[13px] leading-5">{t.log_tail}</pre>}
            </div>
          )}
        </li>
      ))}
    </ul>
  );
}
