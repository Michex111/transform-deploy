import { LoadErrorCard } from "@/components/app/load-error";
import { useState } from "react";
import { useProject } from "@/api/hooks";
import { useEnvironmentMutations } from "@/api/project";
import { useServiceLifecycle, useServiceSettings } from "@/api/service";
import { KV } from "@/components/app/kv";
import { ConfirmDialog } from "@/components/ui/confirm";
import { CopyButton } from "@/components/ui/copy-button";
import { FormCard } from "@/components/ui/form-card";
import { Input } from "@/components/ui/input";
import { RadioCards } from "@/components/ui/radio-card";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { atLeast, useRole } from "@/lib/roles";
import { problem, SettingsFrame } from "./frame";
import { SettingCard } from "./setting-card";
import { SleepCard } from "./sleep-card";

function Settings({ org, seId, group }: { org: string; seId: string; group: (key: string) => boolean }) {
  const q = useServiceSettings(org, seId);
  const canEdit = atLeast(useRole(org), "developer");
  const list = (q.data?.settings ?? []).filter((s) => group(s.key));
  if (q.isLoadingError) return <LoadErrorCard query={q} what="settings" />;
  if (q.isLoading) return <Skeleton className="h-40" />;
  if (list.length === 0) return <p className="text-muted">Nothing to set here.</p>;
  return <>{list.map((s) => <SettingCard key={s.key} org={org} serviceEnvId={seId} s={s} canEdit={canEdit} />)}</>;
}

/** Who the service is, and the settings that are not about how it runs. */
export function ServiceGeneralPage() {
  return (
    <SettingsFrame title="General" description="The service and how it is built.">
      {(se, { org }) => (
        <>
          <FormCard title="Service" description="A service is named in transform.yaml; rename it there.">
            <div className="grid gap-4 sm:grid-cols-3">
              <KV label="Name">{se.service_name}</KV>
              <KV label="Type"><span className="capitalize">{se.service_type}</span></KV>
              <KV label="Environment"><span className="capitalize">{se.environment_name}</span></KV>
            </div>
            <div className="mt-4">
              <div className="mb-1.5 font-medium">Service environment ID</div>
              <Input aria-label="Service environment ID" readOnly value={se.id} className="font-mono" right={<CopyButton value={se.id} label="Copy service environment ID" />} />
            </div>
          </FormCard>
          <Settings org={org} seId={se.id} group={(k) => !k.startsWith("run.")} />
        </>
      )}
    </SettingsFrame>
  );
}

/** How the service runs: instance count and size, port, command. */
export function ServiceRuntimePage() {
  return (
    <SettingsFrame title="Runtime" description="How many instances run, how big they are, and what they run.">
      {(se, { org }) => (se.service_type === "static" ? <p className="text-muted">A static site is served from the edge, so it has no runtime settings.</p> : <><SleepCard org={org} seId={se.id} /><Settings org={org} seId={se.id} group={(k) => k.startsWith("run.") && !k.startsWith("run.sleep.")} /></>)}
    </SettingsFrame>
  );
}

function EnvironmentCards({ org, projectId, environmentId }: { org: string; projectId: string; environmentId: string }) {
  const env = useProject(org, projectId).data?.environments.find((e) => e.id === environmentId);
  const { update } = useEnvironmentMutations(org, projectId);
  const admin = atLeast(useRole(org), "admin");
  const [branch, setBranch] = useState<string>();
  const [auto, setAuto] = useState<"on" | "off">();
  if (!env) return <Skeleton className="h-40" />;
  const b = branch ?? env.branch;
  const a = auto ?? ((env.auto_deploy ?? true) ? "on" : "off");
  const save = (patch: { branch?: string; auto_deploy?: boolean }, what: string) =>
    update.mutate({ id: env.id, ...patch }, { onSuccess: () => { toast.success(what); setBranch(undefined); setAuto(undefined); }, onError: (e) => toast.error(problem(e, "Couldn't save.")) });
  const help = admin ? "Every service in this environment follows this." : "This needs the admin role.";
  return (
    <>
      <FormCard title="Branch" description={`Pushes to this branch deploy to ${env.name}.`} help={help} action={{ label: "Save", disabled: !admin || !b.trim() || b === env.branch, pending: update.isPending, onClick: () => save({ branch: b.trim() }, "Branch saved") }}>
        <Input aria-label="Branch" className="font-mono" value={b} readOnly={!admin} onChange={(e) => setBranch(e.target.value)} />
      </FormCard>
      <FormCard title="Automatic deploys" description="Whether a push deploys on its own." help={help} action={{ label: "Save", disabled: !admin || a === ((env.auto_deploy ?? true) ? "on" : "off"), pending: update.isPending, onClick: () => save({ auto_deploy: a === "on" }, "Saved") }}>
        <RadioCards label="Automatic deploys" value={a} onChange={(v) => admin && setAuto(v)} options={[
          { value: "on", title: "On", description: "Every push to the branch deploys." },
          { value: "off", title: "Off", description: "Pushes wait. Deploy by hand when you are ready." },
        ]} />
      </FormCard>
    </>
  );
}

/** The environment this service lives in (shared with the project's other services). */
export function ServiceEnvironmentPage() {
  return (
    <SettingsFrame title="Environment" description="The branch and deploy behaviour of this service's environment.">
      {(se, { org, projectId }) => <EnvironmentCards org={org} projectId={projectId} environmentId={se.environment_id} />}
    </SettingsFrame>
  );
}

/** Suspend and delete. */
export function ServiceAdvancedPage() {
  const [confirm, setConfirm] = useState<"suspend" | "delete" | null>(null);
  return (
    <SettingsFrame title="Advanced" description="Stop the service, or take it out of use.">
      {(se, { org }) => <Lifecycle org={org} se={se} confirm={confirm} setConfirm={setConfirm} />}
    </SettingsFrame>
  );
}

function Lifecycle({ org, se, confirm, setConfirm }: { org: string; se: import("@/api/types").ServiceEnv; confirm: "suspend" | "delete" | null; setConfirm: (c: "suspend" | "delete" | null) => void }) {
  const life = useServiceLifecycle(org, se.id);
  const role = useRole(org);
  const developer = atLeast(role, "developer");
  const admin = atLeast(role, "admin");
  if (se.deleted) return <p className="text-muted">A deleted service can only be restored.</p>;
  return (
    <>
      <FormCard
        tone="warning"
        title={se.suspended ? "Resume service" : "Suspend service"}
        description={se.suspended ? "The service is stopped: its addresses answer 503 and deployments wait. Resume starts it again with the release that was running." : "Stop the service. Its addresses answer 503 and deployments wait until it is resumed. Nothing is deleted."}
        help={developer ? undefined : "This needs the developer role."}
        action={{
          label: se.suspended ? "Resume Service" : "Suspend Service",
          disabled: !developer,
          pending: life.suspend.isPending || life.resume.isPending,
          onClick: () => (se.suspended ? life.resume.mutate(undefined, { onSuccess: () => toast.success(`Resumed ${se.service_name}`), onError: (e) => toast.error(problem(e, "Couldn't resume.")) }) : setConfirm("suspend")),
        }}
      />
      <FormCard
        tone="danger"
        title="Delete service"
        description="Stop the service and take it out of use. Pushes no longer deploy it. Its history is kept and an admin can restore it."
        help={admin ? "Only an admin can do this." : "This needs the admin role."}
        action={{ label: "Delete Service", disabled: !admin, pending: life.remove.isPending, onClick: () => setConfirm("delete") }}
      />
      <ConfirmDialog
        open={confirm === "suspend"}
        onOpenChange={(o) => !o && setConfirm(null)}
        title={`Suspend ${se.service_name}?`}
        description="Its addresses answer 503 until it is resumed."
        confirmLabel="Suspend"
        onConfirm={() => life.suspend.mutateAsync().then(() => void toast.success(`Suspended ${se.service_name}`))}
      />
      <ConfirmDialog
        open={confirm === "delete"}
        onOpenChange={(o) => !o && setConfirm(null)}
        tone="danger"
        title={`Delete ${se.service_name}?`}
        description="The service stops and pushes no longer deploy it. You can restore it later."
        confirmLabel="Delete"
        requireText={se.service_name}
        onConfirm={() => life.remove.mutateAsync().then(() => void toast.success(`Deleted ${se.service_name}`))}
      />
    </>
  );
}
