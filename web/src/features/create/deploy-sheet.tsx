import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { ApiError } from "@/api/client";
import { useDeployProject } from "@/api/org";
import type { ServiceEnv } from "@/api/types";
import { Button } from "@/components/ui/button";
import { CheckboxList } from "@/components/ui/checkbox-list";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { followDeploy } from "@/lib/follow-deploy";
import { paths } from "@/lib/paths";
import { ProjectField, useScope } from "./scope";

/**
 * Where to watch a deploy: the deployments of the service that was deployed. When several were, the ones of the service the
 * person came from if it is among them, else the project, which lists every service with what it is doing.
 */
export function afterDeploy(org: string, projectId: string, here: Pick<ServiceEnv, "id" | "service_name">[], services: string[], from?: string): string {
  const deployed = services.length ? here.filter((e) => services.includes(e.service_name)) : here;
  const to = deployed.length === 1 ? deployed[0] : deployed.find((e) => e.id === from);
  return to ? paths.deployments(org, projectId, to.id) : paths.project(org, projectId);
}

/** Deploy the head of an environment's branch now (as if it had just been pushed), optionally forced or pinned to a commit. */
export function DeploySheet({ org, initial, onClose }: { org: string; initial: { projectId?: string; se?: string }; onClose: () => void }) {
  const router = useRouter();
  const qc = useQueryClient();
  const scope = useScope(org, initial);
  const deploy = useDeployProject(org, scope.projectId);
  const [environment, setEnvironment] = useState<string>();
  const [services, setServices] = useState<string[]>([]);
  const [force, setForce] = useState(false);
  const [sha, setSha] = useState("");
  const [error, setError] = useState<string>();

  const names = scope.environments.map((e) => e.name);
  useEffect(() => {
    if (names.length && !names.includes(environment ?? "")) setEnvironment(scope.env?.environment_name && names.includes(scope.env.environment_name) ? scope.env.environment_name : names.includes("production") ? "production" : names[0]);
  }, [names.join(","), environment]); // eslint-disable-line react-hooks/exhaustive-deps
  const here = scope.envs.filter((e) => e.environment_name === environment);
  // Opened from a service, the sheet deploys that service unless told otherwise; elsewhere none is ticked, which means all.
  const mine = here.find((e) => e.id === initial.se)?.service_name;
  useEffect(() => setServices(mine ? [mine] : []), [scope.projectId, environment, mine]);

  const branch = scope.environments.find((e) => e.name === environment)?.branch;

  async function submit() {
    setError(undefined);
    try {
      const r = await deploy.mutateAsync({ environment: environment!, force, sha: sha.trim() || undefined, services: services.length ? services : undefined });
      toast.success(`Deploying ${r.sha.slice(0, 7)} to ${environment}`);
      onClose();
      void followDeploy(qc, { org, projectId: scope.projectId!, pushId: r.push_id, environment: environment!, services });
      router.history.push(afterDeploy(org, scope.projectId!, here, services, initial.se));
    } catch (e) {
      setError(e instanceof ApiError ? (e.detail ?? e.title) : "Couldn't start the deployment.");
    }
  }

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Create Deployment" description="Deploy the current head of an environment's branch without waiting for a push."
      footer={<><Button variant="secondary" onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!scope.projectId || !environment || deploy.isPending} onClick={() => void submit()}>{deploy.isPending ? "Deploying…" : "Deploy"}</Button></>}>
      <div className="space-y-5 pb-4">
        <ProjectField scope={scope} />
        <Field label="Environment" hint={branch ? <>Deploys the head of <span className="font-mono">{branch}</span>.</> : undefined}>
          <Select label="Environment" value={environment} onChange={setEnvironment} className="w-full justify-between" options={names.map((n) => ({ value: n, label: n }))} />
        </Field>
        {here.length > 1 && (
          <Field label="Services" hint="Select none to deploy every service in this environment.">
            <CheckboxList label="Services" selected={services} onToggle={(v) => setServices((s) => (s.includes(v) ? s.filter((x) => x !== v) : [...s, v]))} items={[...new Set(here.map((e) => e.service_name))].map((n) => ({ value: n, label: n }))} />
          </Field>
        )}
        <Field label="Commit (optional)" hint="A full commit SHA. Leave empty for the branch head.">
          <Input aria-label="Commit SHA" className="font-mono" placeholder="e.g. 86ea0e9c1f…" value={sha} onChange={(e) => setSha(e.target.value)} />
        </Field>
        <label className="flex items-start gap-2.5">
          <input type="checkbox" className="mt-1 size-4 accent-[var(--ds-blue-700)]" checked={force} onChange={(e) => setForce(e.target.checked)} />
          <span><span className="font-medium">Redeploy even if nothing changed</span><span className="block text-muted">Without this, services whose release is already running are skipped.</span></span>
        </label>
        {error && <div role="alert" className="rounded-md bg-red/10 p-3 text-red">{error}</div>}
      </div>
    </Sheet>
  );
}
