import { GitBranch, GitCommitHorizontal } from "lucide-react";
import { shortSha } from "@/lib/format";

export function Sha({ sha }: { sha: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 align-middle font-mono">
      <GitCommitHorizontal className="size-4 text-muted" strokeWidth={1.5} aria-hidden />
      {shortSha(sha)}
    </span>
  );
}

export function Branch({ name }: { name: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 align-middle font-mono">
      <GitBranch className="size-4 text-muted" strokeWidth={1.5} aria-hidden />
      {name}
    </span>
  );
}
