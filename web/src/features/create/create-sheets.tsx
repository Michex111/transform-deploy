import { DeploySheet } from "./deploy-sheet";
import { DomainSheet } from "./domain-sheet";
import { EnvSheet } from "./env-sheet";

export type CreateKind = "deploy" | "domain" | "env";

/** The sheet for a Create New entry. `initial` is where the person already is (a project, a service). */
export function CreateSheets({ kind, org, initial, onClose }: { kind: CreateKind | undefined; org: string; initial: { projectId?: string; se?: string }; onClose: () => void }) {
  if (kind === "deploy") return <DeploySheet org={org} initial={initial} onClose={onClose} />;
  if (kind === "domain") return <DomainSheet org={org} initial={initial} onClose={onClose} />;
  if (kind === "env") return <EnvSheet org={org} initial={initial} onClose={onClose} />;
  return null;
}
