import { useParams } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import { useBuild, useDeployment, useProject, usePushes } from "@/api/hooks";
import { Branch, Sha } from "@/components/app/commit-ref";
import { KV } from "@/components/app/kv";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { CopyButton } from "@/components/ui/copy-button";
import { Skeleton } from "@/components/ui/skeleton";
import { bytes, when } from "@/lib/format";
import { triggerLabel } from "@/lib/status";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

const OUTCOME: Record<string, string> = { build: "Built", redeploy: "Redeployed", skip: "Skipped" };

function Mono({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center gap-2 py-2">
      <span className="w-28 shrink-0 text-muted">{label}</span>
      <span className="min-w-0 flex-1 truncate font-mono text-[13px]" title={value}>{value}</span>
      <CopyButton value={value} label={`Copy ${label.toLowerCase()}`} />
    </div>
  );
}

/** Where a deployment came from: the commit, why it deployed, and what it built. */
export function DeploymentSourcePage() {
  const { org = "", projectId = "", se = "", deploymentId = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string; deploymentId?: string };
  const d = useDeployment(org, deploymentId).data?.deployment;
  const build = useBuild(org, d?.build_id).data;
  const pushes = usePushes(org, projectId);
  const push = pushes.data?.get(d?.push_id ?? "");
  const project = useProject(org, projectId).data;
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  if (!d) return <div className="mx-auto max-w-5xl p-6"><Skeleton className="h-48" /></div>;

  const branch = project?.environments.find((e) => e.id === selected?.environment_id)?.branch ?? "main";
  const decisions = (push?.decisions ?? []).filter((x) => !selected || (x.service === selected.service_name && x.environment === selected.environment_name));

  return (
    <div className="mx-auto max-w-5xl space-y-4 p-6">
      <Card aria-label="Commit" role="region">
        <CardHeader>
          <CardTitle>Commit</CardTitle>
          {project && <Button asChild variant="secondary" size="sm"><a href={`https://github.com/${project.project.full_name}/commit/${d.sha}`} target="_blank" rel="noreferrer">View on GitHub <ExternalLink strokeWidth={1.5} /></a></Button>}
        </CardHeader>
        <div className="grid gap-5 px-4 pb-4 sm:grid-cols-2">
          <KV label="Commit"><span className="flex items-center gap-1"><Sha sha={d.sha} /><CopyButton value={d.sha} label="Copy commit SHA" /></span></KV>
          <KV label="Branch"><Branch name={branch} /></KV>
          <div className="sm:col-span-2"><KV label="Message">{push?.message ?? (d.push_id && pushes.isLoading ? <Skeleton className="h-5 w-56" /> : <span className="font-normal text-muted">{triggerLabel(d.trigger)}</span>)}</KV></div>
          {push && <KV label="Pushed by">{push.pusher}</KV>}
          {push && <KV label="Received">{when(push.received_at)}</KV>}
        </div>
      </Card>

      <Card aria-label="Why this deployed" role="region">
        <CardHeader><CardTitle>Why this deployed</CardTitle></CardHeader>
        <div className="px-4 pb-4">
          {d.push_id && !push ? (
            pushes.isLoading ? <Skeleton className="h-5 w-72" /> : <p className="text-muted">A push started this deployment. It is too old for what was decided about it to be listed here.</p>
          ) : !push ? (
            <p className="text-muted">This deployment was not started by a push. Its trigger was <span className="text-fg">{triggerLabel(d.trigger).toLowerCase()}</span>.</p>
          ) : decisions.length === 0 ? (
            <p className="text-muted">No decision was recorded for this service.</p>
          ) : (
            <ul className="space-y-4">
              {decisions.map((x, i) => (
                <li key={i}>
                  <div className="flex items-center gap-2"><Pill>{OUTCOME[x.outcome] ?? x.outcome}</Pill><span>{x.reason}</span></div>
                  {x.matched_files && Object.keys(x.matched_files).length > 0 && (
                    <dl className="mt-3 space-y-2 rounded-md bg-[var(--ds-gray-100)] p-3 font-mono text-[13px]">
                      {Object.entries(x.matched_files as Record<string, string[]>).map(([pattern, files]) => (
                        <div key={pattern}>
                          <dt className="text-blue-text">{pattern}</dt>
                          {files.map((f) => <dd key={f} className="pl-4 text-muted">{f}</dd>)}
                        </div>
                      ))}
                    </dl>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      </Card>

      <Card aria-label="Build" role="region">
        <CardHeader><CardTitle>Build</CardTitle></CardHeader>
        <div className="divide-y divide-line px-4 pb-2">
          {!build ? <Skeleton className="my-2 h-16" /> : (
            <>
              <Mono label="Content key" value={build.content_key} />
              {build.image && <Mono label="Image" value={build.image} />}
              {build.image_digest && <Mono label="Digest" value={build.image_digest} />}
              {build.artifact_sha256 && <Mono label="Archive digest" value={build.artifact_sha256} />}
              {(build.image_size ?? build.artifact_size) ? <div className="flex gap-2 py-2"><span className="w-28 shrink-0 text-muted">Size</span><span className="num">{bytes((build.image_size ?? build.artifact_size)!)}</span></div> : null}
              {!build.image && !build.artifact_sha256 && <p className="py-3 text-muted">This build produced no image.</p>}
            </>
          )}
        </div>
      </Card>
    </div>
  );
}
