import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { Lock, Search } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { ApiError } from "@/api/client";
import { useImportProject, useInstallations, useRepos } from "@/api/org";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { cn } from "@/lib/cn";
import { paths } from "@/lib/paths";

/**
 * Import a repository as a project, in three steps that live on one screen: pick the GitHub installation, pick a
 * repository (already-imported ones link to their project; archived ones can't be chosen), then confirm the config path.
 */
export function ImportProjectSheet({ org, onClose }: { org: string; onClose: () => void }) {
  const router = useRouter();
  const qc = useQueryClient();
  const inst = useInstallations(org);
  const installations = inst.data?.items ?? [];
  const [installationId, setInstallationId] = useState<string | undefined>();
  const [filter, setFilter] = useState("");
  const [repoId, setRepoId] = useState<number | undefined>();
  const [configPath, setConfigPath] = useState("transform.yaml");
  const [error, setError] = useState<string | undefined>();
  const importer = useImportProject(org);

  useEffect(() => {
    if (!installationId && installations[0]) setInstallationId(installations[0].id);
  }, [installations, installationId]);

  const repos = useRepos(org, installationId);
  const shown = useMemo(() => (repos.data ?? []).filter((r) => r.full_name.toLowerCase().includes(filter.toLowerCase())), [repos.data, filter]);
  const chosen = repos.data?.find((r) => r.repo_id === repoId);

  async function submit() {
    if (!chosen || !installationId) return;
    setError(undefined);
    try {
      const res = await importer.mutateAsync({ installation_id: installationId, repo_id: chosen.repo_id, config_path: configPath.trim() || undefined });
      toast.success(`Imported ${chosen.full_name}`);
      await qc.invalidateQueries({ queryKey: ["projects", org] });
      router.history.push(paths.project(org, res.project.id));
    } catch (e) {
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't import this repository.");
    }
  }

  return (
    <Sheet
      open
      onOpenChange={(o) => !o && onClose()}
      title="Import Project"
      description="Choose a GitHub repository to deploy. Its transform.yaml says which services it has."
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button disabled={!chosen || importer.isPending} onClick={() => void submit()}>{importer.isPending ? "Importing…" : "Import"}</Button>
        </>
      }
    >
      {inst.isLoading ? (
        <Skeleton className="h-40" />
      ) : installations.length === 0 ? (
        <div className="rounded-md bg-surface p-6 text-center shadow-card">
          <div className="font-medium">Connect GitHub</div>
          <p className="mx-auto mt-1 max-w-sm text-muted">Install the Transform GitHub App on your account or organization, then come back to pick a repository.</p>
          <Button asChild className="mt-4"><a href={inst.data?.connect_path ?? `/auth/github/install?org=${org}`}>Install the GitHub App</a></Button>
        </div>
      ) : (
        <div className="space-y-5 pb-4">
          {installations.length > 1 && (
            <Field label="GitHub account">
              <Select label="GitHub account" value={installationId} onChange={(v) => { setInstallationId(v); setRepoId(undefined); }} options={installations.map((i) => ({ value: i.id, label: i.account_login, hint: i.account_type }))} className="w-full justify-between" />
            </Field>
          )}
          <Field label="Repository">
            <Input aria-label="Search repositories" placeholder="Search repositories…" left={<Search strokeWidth={1.5} />} value={filter} onChange={(e) => setFilter(e.target.value)} />
            <div role="listbox" aria-label="Repositories" className="mt-2 max-h-72 overflow-auto rounded-md bg-surface shadow-[0_0_0_1px_var(--ds-alpha-200)]">
              {repos.isLoading && [0, 1, 2].map((i) => <div key={i} className="h-11 border-b border-line p-3 last:border-0"><Skeleton className="h-4 w-40" /></div>)}
              {shown.map((r) => {
                const imported = !!r.project_id;
                const disabled = imported || r.archived;
                const row = (
                  <>
                    <span className="min-w-0 flex-1 truncate">{r.full_name}</span>
                    {r.private && <Lock className="size-3.5 text-muted" strokeWidth={1.5} aria-label="Private" />}
                    {r.archived && <Pill>Archived</Pill>}
                    {imported && <Pill>Imported</Pill>}
                    <span className="font-mono text-xs text-muted">{r.default_branch}</span>
                  </>
                );
                return imported ? (
                  <a key={r.repo_id} href={paths.project(org, r.project_id!)} onClick={(e) => { e.preventDefault(); router.history.push(paths.project(org, r.project_id!)); }} className="flex h-11 items-center gap-3 border-b border-line px-3 last:border-0 hover:bg-hover">{row}</a>
                ) : (
                  <button key={r.repo_id} role="option" aria-selected={r.repo_id === repoId} disabled={disabled} onClick={() => setRepoId(r.repo_id)} className={cn("flex h-11 w-full items-center gap-3 border-b border-line px-3 text-left last:border-0 hover:bg-hover disabled:cursor-not-allowed disabled:opacity-50", r.repo_id === repoId && "bg-blue/10 shadow-[inset_0_0_0_1px_var(--ds-blue-700)]")}>{row}</button>
                );
              })}
              {!repos.isLoading && shown.length === 0 && <div className="p-6 text-center text-muted">No repositories match.</div>}
            </div>
          </Field>
          <Field label="Configuration file" hint="Path to the transform.yaml in the repository. Leave it unless the file lives elsewhere.">
            <Input aria-label="Configuration file" className="font-mono" value={configPath} onChange={(e) => setConfigPath(e.target.value)} />
          </Field>
          {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
        </div>
      )}
    </Sheet>
  );
}
