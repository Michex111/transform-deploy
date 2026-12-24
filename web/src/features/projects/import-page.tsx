import { useQueryClient } from "@tanstack/react-query";
import { useParams, useRouter } from "@tanstack/react-router";
import { AlertTriangle, ArrowLeft, Box, Lock, Plus, Search, Trash2 } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useIdentityMutations } from "@/api/account";
import { ApiError, get, isNoGitHub, patch } from "@/api/client";
import { useMe } from "@/api/hooks";
import { MOCK } from "@/api/mock-flag";
import { useImportProject, useInstallations, useRepoConfig, useRepos } from "@/api/org";
import type { GitHubRepo, ServiceEnv } from "@/api/types";
import { errorText, LoadError } from "@/components/app/load-error";
import { GitHubMark } from "@/components/app/logo";
import { NavLink } from "@/components/app/nav-link";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toaster";
import { NoGitHub } from "./no-github";
import { cn } from "@/lib/cn";
import { isEnvKey, parseDotenv } from "@/lib/dotenv";
import { paths } from "@/lib/paths";
import { atLeast, useRole } from "@/lib/roles";

interface Var {
  key: string;
  value: string;
  secret: boolean;
}
const emptyVar = (): Var => ({ key: "", value: "", secret: true });

/** `owner/name` from a GitHub address (or that form typed directly). */
export function repoFromUrl(text: string): string | undefined {
  const m = /^(?:(?:https?:\/\/)?(?:www\.)?github\.com\/|git@github\.com:)?([\w.-]+)\/([\w.-]+?)(?:\.git)?(?:\/.*)?$/i.exec(text.trim());
  return m ? `${m[1]}/${m[2]}` : undefined;
}

/** The services appear once the control plane has read the new project's configuration; wait a while for them. */
async function waitForServices(org: string, projectId: string, tries = 20): Promise<ServiceEnv[]> {
  for (let i = 0; i < tries; i++) {
    const { items } = await get<{ items: ServiceEnv[] }>(`/api/v1/orgs/${encodeURIComponent(org)}/projects/${projectId}/service-envs`);
    if (items.length) return items;
    await new Promise((r) => setTimeout(r, 1000));
  }
  return [];
}

function ConnectGitHub({ org }: { org: string }) {
  const { link } = useIdentityMutations();
  return (
    <Card className="p-8 text-center">
      <GitHubMark className="mx-auto size-8" />
      <h2 className="mt-3 text-lg font-semibold tracking-[var(--tracking-ui)]">Connect your GitHub account</h2>
      <p className="mx-auto mt-1 max-w-md text-muted">A project is one of your GitHub repositories, so we need to know which GitHub account is yours. You only do this once, then you come back here.</p>
      {MOCK ? (
        <Button variant="primary" className="mt-4" disabled={link.isPending} onClick={() => link.mutate("github", { onError: (e) => toast.error(errorText(e)) })}>Connect GitHub</Button>
      ) : (
        <Button asChild variant="primary" className="mt-4"><a href={`/auth/github/link?return_to=${encodeURIComponent(paths.importProject(org))}`}>Connect GitHub</a></Button>
      )}
    </Card>
  );
}

/** Pick a repository (or paste its address), see what it will run, set its variables, and import it. */
export function ImportPage() {
  const { org = "" } = useParams({ strict: false }) as { org?: string };
  const router = useRouter();
  const qc = useQueryClient();
  const admin = atLeast(useRole(org), "admin");
  const me = useMe().data;
  // Only an explicit null means "not linked": a control plane that doesn't report it is not blocked here (it still refuses).
  const needsGitHub = me !== undefined && me.github === null;
  const inst = useInstallations(org, admin);
  const installations = inst.data?.items ?? [];
  const [installationId, setInstallationId] = useState<string>();
  const [filter, setFilter] = useState("");
  const [url, setUrl] = useState("");
  const [urlError, setUrlError] = useState<string>();
  const [repo, setRepo] = useState<GitHubRepo>();
  const [configPath, setConfigPath] = useState("transform.yaml");
  const [vars, setVars] = useState<Var[]>([emptyVar()]);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState<string>();
  const importer = useImportProject(org);
  const repos = useRepos(org, installationId);
  const config = useRepoConfig(org, installationId, repo?.repo_id, configPath.trim());
  const shown = useMemo(() => (repos.data ?? []).filter((r) => r.full_name.toLowerCase().includes(filter.toLowerCase())), [repos.data, filter]);

  useEffect(() => {
    if (!installationId && installations[0]) setInstallationId(installations[0].id);
  }, [installations, installationId]);

  function pasteUrl() {
    const full = repoFromUrl(url);
    if (!full) return setUrlError("That doesn't look like a GitHub repository address.");
    const hit = repos.data?.find((r) => r.full_name.toLowerCase() === full.toLowerCase());
    if (!hit) return setUrlError(`${full} isn't in this GitHub account's installation. Give the GitHub App access to it, or choose another account.`);
    if (hit.project_id) return router.history.push(paths.project(org, hit.project_id));
    if (hit.archived) return setUrlError(`${full} is archived, so it can't be imported.`);
    setUrlError(undefined);
    setRepo(hit);
  }

  const setVar = (i: number, v: Partial<Var>) => setVars((cur) => cur.map((x, j) => (j === i ? { ...x, ...v } : x)));
  /** Pasting a .env file into a name field fills one row per line. */
  function paste(i: number, text: string): boolean {
    const parsed = text.includes("=") ? parseDotenv(text) : [];
    if (!parsed.length) return false;
    setVars((cur) => [...cur.slice(0, i), ...parsed.map((p) => ({ ...p, secret: true })), ...cur.slice(i + 1)].filter((v) => v.key || v.value));
    return true;
  }

  const filled = vars.filter((v) => v.key.trim() || v.value);
  const badVar = filled.find((v) => !isEnvKey(v.key.trim()));
  const services = config.data?.services ?? [];

  async function submit() {
    if (!repo || !installationId || badVar) return;
    setError(undefined);
    setBusy("Importing…");
    let projectId: string;
    try {
      projectId = (await importer.mutateAsync({ installation_id: installationId, repo_id: repo.repo_id, config_path: configPath.trim() || undefined })).project.id;
    } catch (e) {
      setBusy(undefined);
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't import this repository.");
      return;
    }
    // The project exists now: whatever happens to its variables, go to it.
    if (filled.length) {
      setBusy("Setting variables…");
      try {
        const envs = (await waitForServices(org, projectId)).filter((e) => e.environment_name === "production");
        if (!envs.length) throw new Error("its services haven't appeared yet");
        const set = filled.map((v) => ({ key: v.key.trim(), value: v.value, secret: v.secret }));
        for (const e of envs) await patch(`/api/v1/orgs/${encodeURIComponent(org)}/service-envs/${e.id}/env`, { set });
      } catch (e) {
        toast.error(`Imported, but the variables weren't saved: ${errorText(e)}. Add them on the Environment Variables page.`);
      }
    }
    toast.success(`Imported ${repo.full_name}`);
    await qc.invalidateQueries({ queryKey: ["projects", org] });
    router.history.push(paths.project(org, projectId));
  }

  const back = <NavLink href={paths.org(org)} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-fg"><ArrowLeft className="size-4" strokeWidth={1.5} /> Projects</NavLink>;

  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      {back}
      <PageHeader title="Import Project" description="Choose a GitHub repository to deploy. Its transform.yaml says which services it has." />
      {!admin ? (
        <Card className="p-6 text-muted">Only admins can import repositories. Ask one to add yours.</Card>
      ) : isNoGitHub(inst.error) ? (
        <NoGitHub />
      ) : needsGitHub ? (
        <ConnectGitHub org={org} />
      ) : inst.isLoadingError ? (
        <Card><LoadError query={inst} what="your GitHub accounts" /></Card>
      ) : inst.isLoading || !me ? (
        <Skeleton className="h-64" />
      ) : installations.length === 0 ? (
        <Card className="p-8 text-center">
          <div className="font-medium">Connect GitHub</div>
          <p className="mx-auto mt-1 max-w-sm text-muted">Install the Transform GitHub App on your account or organization, then come back to pick a repository.</p>
          <Button asChild className="mt-4"><a href={inst.data?.connect_path ?? `/auth/github/install?org=${org}`}>Install the GitHub App</a></Button>
        </Card>
      ) : !repo ? (
        <Card className="space-y-4 p-5">
          <Field label="Repository address" hint={urlError ? <span role="alert" className="text-red">{urlError}</span> : "Paste a GitHub URL, or choose from the list below."}>
            <div className="flex gap-2">
              <Input aria-label="Repository address" className="font-mono" placeholder="https://github.com/owner/repo" wrapperClassName="flex-1" value={url} onChange={(e) => { setUrl(e.target.value); setUrlError(undefined); }} onKeyDown={(e) => e.key === "Enter" && pasteUrl()} />
              <Button variant="primary" disabled={!url.trim() || !repos.data} onClick={pasteUrl}>Continue</Button>
            </div>
          </Field>
          <div className="flex flex-wrap items-center gap-2 border-t border-line pt-4">
            {installations.length > 1 && <Select label="GitHub account" value={installationId} onChange={(v) => setInstallationId(v)} options={installations.map((i) => ({ value: i.id, label: i.account_login, hint: i.account_type }))} />}
            <Input aria-label="Search repositories" placeholder="Search repositories…" left={<Search strokeWidth={1.5} />} wrapperClassName="min-w-48 flex-1" value={filter} onChange={(e) => setFilter(e.target.value)} />
          </div>
          <div role="listbox" aria-label="Repositories" className="max-h-96 overflow-auto rounded-md shadow-[0_0_0_1px_var(--ds-alpha-200)]">
            {repos.isLoading && [0, 1, 2].map((i) => <div key={i} className="h-11 border-b border-line p-3 last:border-0"><Skeleton className="h-4 w-40" /></div>)}
            {shown.map((r) => {
              const row = (
                <>
                  <span className="min-w-0 flex-1 truncate">{r.full_name}</span>
                  {r.private && <Lock className="size-3.5 text-muted" strokeWidth={1.5} aria-label="Private" />}
                  {r.archived && <Pill>Archived</Pill>}
                  {r.project_id && <Pill>Imported</Pill>}
                  <span className="font-mono text-xs text-muted">{r.default_branch}</span>
                </>
              );
              const cls = "flex h-11 w-full items-center gap-3 border-b border-line px-3 text-left last:border-0 hover:bg-hover";
              return r.project_id ? (
                <NavLink key={r.repo_id} href={paths.project(org, r.project_id)} className={cls}>{row}</NavLink>
              ) : (
                <button key={r.repo_id} role="option" aria-selected={false} disabled={r.archived} onClick={() => setRepo(r)} className={cn(cls, "disabled:cursor-not-allowed disabled:opacity-50")}>{row}</button>
              );
            })}
            {repos.isLoadingError && <LoadError query={repos} what="repositories" />}
            {!repos.isLoading && !repos.isLoadingError && shown.length === 0 && <div className="p-6 text-center text-muted">No repositories match.</div>}
          </div>
        </Card>
      ) : (
        <>
          <Card className="flex items-center gap-3 p-4">
            <GitHubMark className="size-4" />
            <span className="min-w-0 flex-1 truncate font-medium">{repo.full_name} <span className="font-mono text-xs font-normal text-muted">{repo.default_branch}</span></span>
            <Button variant="ghost" size="sm" disabled={!!busy} onClick={() => { setRepo(undefined); setError(undefined); }}>Change</Button>
          </Card>

          <Card className="space-y-4 p-5">
            <Field label="Configuration file" hint="Path to the transform.yaml in the repository. Leave it unless the file lives elsewhere.">
              <Input aria-label="Configuration file" className="font-mono" value={configPath} onChange={(e) => setConfigPath(e.target.value)} />
            </Field>
            <section aria-label="Services">
              <h2 className="mb-2 font-medium">Services</h2>
              {config.isLoading ? (
                <Skeleton className="h-12" />
              ) : config.isError ? (
                <p className="text-muted">Couldn't read the file ({errorText(config.error)}). You can still import.</p>
              ) : config.data && !config.data.found ? (
                <p className="flex items-start gap-2 text-amber"><AlertTriangle className="mt-0.5 size-4 shrink-0" strokeWidth={1.5} aria-hidden />No {config.data.path} on {repo.default_branch}. You can import now; nothing deploys until you add one.</p>
              ) : config.data?.errors.length ? (
                <div role="alert" className="rounded-md bg-red/10 p-3 text-red">
                  <div className="font-medium">{config.data.path} has errors, so nothing would deploy.</div>
                  <ul className="mt-1 list-disc pl-5 font-mono text-[13px]">{config.data.errors.map((e) => <li key={e}>{e}</li>)}</ul>
                </div>
              ) : (
                <ul className="divide-y divide-line rounded-md shadow-[0_0_0_1px_var(--ds-alpha-200)]">
                  {services.map((s) => (
                    <li key={s.name} className="flex h-11 items-center gap-3 px-3"><Box className="size-4 text-muted" strokeWidth={1.5} aria-hidden /><span className="flex-1 font-medium">{s.name}</span><span className="capitalize text-muted">{s.type}</span></li>
                  ))}
                </ul>
              )}
            </section>
          </Card>

          <Card className="p-5">
            <h2 className="font-medium">Environment variables</h2>
            <p className="mt-1 text-muted">Set on every production service. You can paste a whole .env file into a name field.</p>
            <ul className="mt-3 space-y-2">
              {vars.map((v, i) => (
                <li key={i} className="flex flex-wrap items-center gap-2">
                  <Input aria-label={`Variable name ${i + 1}`} className="font-mono" placeholder="NAME" wrapperClassName="min-w-32 flex-1" value={v.key} onChange={(e) => setVar(i, { key: e.target.value })} onPaste={(e) => { if (paste(i, e.clipboardData.getData("text"))) e.preventDefault(); }} />
                  <Input aria-label={`Variable value ${i + 1}`} className="font-mono" placeholder="value" type={v.secret ? "password" : "text"} autoComplete="off" wrapperClassName="min-w-32 flex-1" value={v.value} onChange={(e) => setVar(i, { value: e.target.value })} />
                  <label className="flex items-center gap-2 text-[13px] text-muted"><Switch label={`Secret ${i + 1}`} checked={v.secret} onChange={(secret) => setVar(i, { secret })} /> Secret</label>
                  <Button variant="ghost" size="icon" aria-label={`Remove variable ${i + 1}`} disabled={vars.length === 1 && !v.key && !v.value} onClick={() => setVars((cur) => (cur.length === 1 ? [emptyVar()] : cur.filter((_, j) => j !== i)))}><Trash2 strokeWidth={1.5} /></Button>
                </li>
              ))}
            </ul>
            <Button variant="ghost" size="sm" className="mt-2" onClick={() => setVars((cur) => [...cur, emptyVar()])}><Plus strokeWidth={1.5} /> Add another</Button>
            {badVar && <p role="alert" className="mt-2 text-red">Names use letters, numbers and underscores, and don't start with a number.</p>}
          </Card>

          {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" disabled={!!busy} onClick={() => router.history.push(paths.org(org))}>Cancel</Button>
            <Button variant="primary" disabled={!!busy || !!badVar || config.isLoading} onClick={() => void submit()}>{busy ?? (services.length ? "Import and Deploy" : "Import")}</Button>
          </div>
        </>
      )}
    </div>
  );
}
