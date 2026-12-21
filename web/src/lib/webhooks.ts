import type { WebhookEventKind } from "@/api/types";

/** The events a webhook can listen to, grouped the way the picker shows them. */
export const WEBHOOK_GROUPS: { title: string; events: { kind: WebhookEventKind; label: string }[] }[] = [
  { title: "Deployments", events: [{ kind: "deploy.started", label: "Deployment started" }, { kind: "deploy.succeeded", label: "Deployment succeeded" }, { kind: "deploy.failed", label: "Deployment failed" }] },
  { title: "Services", events: [{ kind: "instance.restarted", label: "Instance restarted" }, { kind: "service.sleeping", label: "Service fell asleep" }, { kind: "service.woke", label: "Service woke" }] },
  { title: "Alerts", events: [{ kind: "alert.fired", label: "Alert fired" }, { kind: "alert.resolved", label: "Alert resolved" }] },
  { title: "Usage", events: [{ kind: "usage.threshold", label: "Usage reached a threshold" }] },
  { title: "Members", events: [{ kind: "member.added", label: "Member added" }, { kind: "member.removed", label: "Member removed" }] },
];
export const eventLabel = (k: string) => WEBHOOK_GROUPS.flatMap((g) => g.events).find((e) => e.kind === k)?.label ?? k;

export const money = (cents: number) => (cents % 100 === 0 ? `$${cents / 100}` : `$${(cents / 100).toFixed(2)}`);
