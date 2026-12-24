import { useState } from "react";
import { useBuild } from "@/api/hooks";
import { useCancelBuild } from "@/api/service";
import { Avatar } from "@/components/app/avatar";
import { BuildLogPanel } from "@/components/app/build-log-panel";
import { Branch, Sha } from "@/components/app/commit-ref";
import { KV } from "@/components/app/kv";
import { Pill } from "@/components/app/pill";
import { StatusDot, type Status } from "@/components/app/status-dot";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import { durationBetween, when } from "@/lib/format";
import { isMoving, type PendingRelease } from "@/lib/releases";

export const PENDING: Record<PendingRelease["state"], { status: Status; label: string; explain: string }> = {
  checking: { status: "queued", label: "Checking", explain: "Working out which services this commit changes." },
  queued: { status: "queued", label: "Queued", explain: "Waiting for a builder." },
  building: { status: "building", label: "Building", explain: "The build is running." },
  starting: { status: "building", label: "Deploying", explain: "The build is done. The new release is starting." },
  failed: { status: "error", label: "Build failed", explain: "The build failed, so nothing was deployed. The release that was running is still live." },
  canceled: { status: "canceled", label: "Canceled", explain: "The build was canceled, so nothing was deployed." },
  refused: { status: "error", label: "Not deployed", explain: "Nothing was built." },
};
export const PendingDot = ({ r }: { r: PendingRelease }) => <StatusDot status={PENDING[r.state].status} label={PENDING[r.state].label} className="text-fg" />;

/** A row of the deployments list for a release that is still building, or that never became a deployment. */
export function PendingRow({ r, env, onOpen }: { r: PendingRelease; env: string; onOpen: () => void }) {
  return (
    <div className="group relative flex h-12 items-center gap-6 border-b border-line px-3 last:border-0 hover:bg-hover/50">
      <button className="absolute inset-0 outline-offset-[-2px]" aria-label={`Open build of ${r.push.after_sha.slice(0, 7)}`} onClick={onOpen} />
      <div className="min-w-0 flex-1 truncate font-medium">{r.push.message}</div>
      <div className="flex w-40 shrink-0 items-center gap-2"><PendingDot r={r} /><span className="num text-muted">{durationBetween(r.build?.started_at, r.build?.finished_at)}</span></div>
      <div className="hidden w-28 shrink-0 md:block"><Pill className="capitalize">{env}</Pill></div>
      <div className="hidden w-24 shrink-0 items-center md:flex"><Sha sha={r.push.after_sha} /></div>
      <div className="hidden w-20 shrink-0 items-center lg:flex"><Branch name={r.push.ref.replace("refs/heads/", "")} /></div>
      <div className="flex w-28 shrink-0 items-center justify-end gap-2 whitespace-nowrap text-muted"><span>{when(r.push.received_at)}</span><span className="flex size-5 shrink-0"><Avatar name={r.push.pusher} size={20} /></span></div>
      <span aria-hidden className="size-8 shrink-0" />
    </div>
  );
}

/** The build behind a pending row: where it stands, and its log as it is written. */
export function BuildSheet({ org, r, developer, onClose }: { org: string; r: PendingRelease; developer: boolean; onClose: () => void }) {
  const fresh = useBuild(org, r.build?.id).data;
  const build = fresh ?? r.build;
  const cancel = useCancelBuild(org);
  const [stopping, setStopping] = useState(false);
  const running = build?.status === "queued" || build?.status === "running";
  const s = PENDING[r.state];
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title={isMoving(r) ? "Deployment in progress" : s.label} description={r.push.message}
      footer={<><Button variant="secondary" onClick={onClose}>Close</Button>{developer && running && <Button variant="danger" onClick={() => setStopping(true)}>Cancel Build</Button>}</>}>
      <div className="space-y-5 pb-4">
        <div className="grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-4">
          <KV label="Status"><PendingDot r={r} /></KV>
          <KV label="Commit"><Sha sha={r.push.after_sha} /></KV>
          <KV label="Started by">{r.push.pusher}</KV>
          <KV label="Started">{when(r.push.received_at)}</KV>
        </div>
        <p role={isMoving(r) ? "status" : "alert"} className={s.status === "error" ? "rounded-md bg-red/10 px-3 py-2 text-red" : "text-muted"}>{r.reason ? `${r.reason}. ` : ""}{s.explain}</p>
        {build && (
          <section aria-label="Build log" className="overflow-hidden rounded-md shadow-card">
            <BuildLogPanel org={org} build={build} />
          </section>
        )}
      </div>
      <ConfirmDialog open={stopping} onOpenChange={setStopping} title="Cancel this build?" description="Stops the build, so nothing is deployed. The release that is running stays live." confirmLabel="Cancel Build" tone="danger"
        onConfirm={async () => {
          if (build) await cancel.mutateAsync(build.id);
          toast.success("Build canceled");
          onClose();
        }} />
    </Sheet>
  );
}
