import { AlertTriangle } from "lucide-react";
import { useEnvWarnings } from "@/api/env";
import { atLeast, useRole } from "@/lib/roles";

/** Says when a production secret is reused outside production. `service` narrows it to one service. */
export function SecretWarnings({ org, projectId, service }: { org: string; projectId: string; service?: string }) {
  const developer = atLeast(useRole(org), "developer");
  const items = (useEnvWarnings(org, projectId, developer).data ?? []).filter((w) => !service || w.service === service);
  if (!items.length) return null;
  return (
    <div role="status" aria-label="Shared secrets" className="mb-4 rounded-md bg-amber/10 px-4 py-3 text-amber">
      <div className="flex items-start gap-3">
        <AlertTriangle className="mt-0.5 size-4 shrink-0" strokeWidth={1.5} aria-hidden />
        <div className="min-w-0">
          <p>A production secret is also used outside production. Give each environment its own value.</p>
          <ul className="mt-1 space-y-0.5">
            {items.map((w) => (
              <li key={`${w.service}/${w.key}`}><span className="font-mono text-[13px]">{w.key}</span> · {w.service}, also in {w.environments.join(", ")}</li>
            ))}
          </ul>
        </div>
      </div>
    </div>
  );
}
