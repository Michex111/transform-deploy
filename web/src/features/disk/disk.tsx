import { LoadErrorCard } from "@/components/app/load-error";
import { useParams } from "@tanstack/react-router";
import { AlertTriangle, HardDrive, Info } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useDeleteDisk, useDisk } from "@/api/service";
import { EmptyState } from "@/components/app/empty-state";
import { KV } from "@/components/app/kv";
import { PageHeader } from "@/components/app/page-header";
import { Pill } from "@/components/app/pill";
import { ConfirmDialog } from "@/components/ui/confirm";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { FormCard } from "@/components/ui/form-card";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toaster";
import { binarySize, when } from "@/lib/format";
import { atLeast, useRole } from "@/lib/roles";
import { useSelectedServiceEnv } from "@/lib/useServiceEnv";

function Banner({ tone, title, children }: { tone: "amber" | "red" | "blue"; title: string; children: ReactNode }) {
  const color = { amber: "text-amber", red: "text-red", blue: "text-blue" }[tone];
  return (
    <div role="status" className="flex gap-3 rounded-md bg-surface p-4 shadow-card">
      {tone === "blue" ? <Info className={`mt-0.5 size-4 shrink-0 ${color}`} strokeWidth={1.5} /> : <AlertTriangle className={`mt-0.5 size-4 shrink-0 ${color}`} strokeWidth={1.5} />}
      <div>
        <div className="font-medium">{title}</div>
        <div className="mt-0.5 text-muted">{children}</div>
      </div>
    </div>
  );
}

const ORIGIN = { "transform.yaml": "transform.yaml", override: "Override" } as const;

/** The service's persistent disk: how full it is, where it is configured, and what happens once it is detached. */
export function DiskPage() {
  const { org = "", projectId = "", se = "" } = useParams({ strict: false }) as { org?: string; projectId?: string; se?: string };
  const { selected } = useSelectedServiceEnv(org, projectId, se);
  const q = useDisk(org, selected?.id);
  const del = useDeleteDisk(org, selected?.id);
  const role = useRole(org);
  const [confirm, setConfirm] = useState(false);
  const d = q.data;
  const isStatic = selected?.service_type === "static";

  return (
    <div className="mx-auto max-w-3xl p-6">
      <PageHeader title="Disk" description="Storage that stays when the service is redeployed." />
      {q.isLoadingError ? <LoadErrorCard query={q} what="the disk" /> : !selected || q.isLoading ? (
        <Skeleton className="h-64" />
      ) : isStatic ? (
        <Card><EmptyState icon={<HardDrive strokeWidth={1.5} />} title="No disk">A static site is served from the edge and has no persistent storage.</EmptyState></Card>
      ) : !d || (!d.attached && !d.status) ? (
        <Card>
          <EmptyState icon={<HardDrive strokeWidth={1.5} />} title="This service has no disk">
            Add <code className="font-mono text-[13px]">run.disk.mount_path</code> and <code className="font-mono text-[13px]">run.disk.size</code> to transform.yaml, then deploy. Without a disk, files written by the container are lost on every deploy.
          </EmptyState>
        </Card>
      ) : (
        <div className="grid gap-4">
          {d.warning === "full" && <Banner tone="red" title="The disk is full">Writes fail until space is freed or the disk is made larger.</Banner>}
          {d.warning === "nearly_full" && <Banner tone="amber" title="The disk is nearly full">Free some space or raise <code className="font-mono text-[13px]">run.disk.size</code> before it fills.</Banner>}
          {!d.attached && d.status === "removing" && (
            <Banner tone="amber" title="The disk was detached">
              Its data is kept{d.delete_after ? ` until ${new Date(d.delete_after).toLocaleDateString("en", { month: "short", day: "numeric", year: "numeric" })}` : ""}, then deleted. Attach a disk again before then to keep it.
            </Banner>
          )}
          {d.status === "removed" && <Banner tone="blue" title="The data is deleted">The disk's data was removed from its host and cannot be brought back.</Banner>}

          <Card role="region" aria-label="Usage">
            <CardHeader>
              <CardTitle>Usage</CardTitle>
              {d.attached ? <Pill solid>Attached</Pill> : <Pill>{d.status === "removed" ? "Deleted" : "Detached"}</Pill>}
            </CardHeader>
            <div className="grid gap-5 px-4 pb-4">
              {d.size_bytes != null && d.status !== "removed" && <Meter label="Used" used={d.used_bytes ?? 0} cap={d.size_bytes} format={binarySize} hint={d.used_at ? `Measured ${when(d.used_at)} by its host` : undefined} />}
              <div className="grid gap-4 sm:grid-cols-3">
                <KV label="Mount path"><span className="font-mono text-[13px]">{d.mount_path ?? "—"}</span></KV>
                <KV label="Configured in">{d.origin ? ORIGIN[d.origin] : "—"}</KV>
                <KV label="Host">{d.host ?? "—"}</KV>
                <KV label="Storage">{d.driver === "local" ? "Local volume" : d.driver}</KV>
                <KV label="Size limit">{d.limit === "soft" ? "Soft: measured and warned about" : "Hard: enforced by the host"}</KV>
              </div>
            </div>
          </Card>

          {!d.attached && d.status === "removing" && (
            <FormCard
              tone="danger"
              title="Delete disk data"
              description="Remove the data now instead of waiting for the retention period. It is deleted from its host as soon as nothing uses it and cannot be brought back."
              help={atLeast(role, "admin") ? "Only an admin can do this." : "This needs the admin role."}
              action={{ label: "Delete Data", disabled: !atLeast(role, "admin"), pending: del.isPending, onClick: () => setConfirm(true) }}
            />
          )}
          <ConfirmDialog
            open={confirm}
            onOpenChange={setConfirm}
            tone="danger"
            title="Delete the disk's data?"
            description={<>All files on the disk of <b>{selected.service_name}</b> are deleted for good.</>}
            confirmLabel="Delete Data"
            requireText={selected.service_name}
            onConfirm={() => del.mutateAsync().then(() => void toast.success("Disk data deleted"))}
          />
        </div>
      )}
    </div>
  );
}
