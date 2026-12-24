import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get, patch, post, put } from "./client";
import { meQuery } from "./hooks";
import type { Billing, Invoice, ProjectProtection, Protection, SpendSettings, Webhook, WebhookDelivery, WebhookEventKind } from "./types";

const base = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export const useBilling = (org: string, enabled = true) => useQuery({ queryKey: ["billing", org], enabled: !!org && enabled, queryFn: () => get<Billing>(`${base(org)}/billing`) });
export function useBillingMutations(org: string) {
  const qc = useQueryClient();
  /** A plan change reaches the limits of every page: refresh them all. */
  const done = () => Promise.all(["billing", "plan", "platform-limits", "invoices", "spend"].map((k) => qc.invalidateQueries({ queryKey: [k, org] })));
  return {
    email: useMutation({ mutationFn: (billing_email: string) => patch<Billing>(`${base(org)}/billing`, { billing_email }), onSuccess: (b) => qc.setQueryData(["billing", org], b) }),
    checkout: useMutation({ mutationFn: (b: { plan: string; interval: "month" | "year" }) => post<{ url: string }>(`${base(org)}/billing/checkout`, b), onSuccess: done }),
    portal: useMutation({ mutationFn: () => post<{ url: string }>(`${base(org)}/billing/portal`) }),
    cancel: useMutation({ mutationFn: () => post<Billing>(`${base(org)}/billing/cancel`), onSuccess: done }),
  };
}
export const useSpend = (org: string, enabled = true) => useQuery({ queryKey: ["spend", org], enabled: !!org && enabled, queryFn: () => get<SpendSettings>(`${base(org)}/billing/spend`) });
export function useSetSpend(org: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (b: { limit_cents: number | null; alerts: number[]; pause_at_limit: boolean }) => put<SpendSettings>(`${base(org)}/billing/spend`, b), onSuccess: (s) => qc.setQueryData(["spend", org], s) });
}
export const useInvoices = (org: string) => useQuery({ queryKey: ["invoices", org], enabled: !!org, queryFn: () => get<{ items: Invoice[] }>(`${base(org)}/invoices`).then((r) => r.items) });

export const useWebhooks = (org: string) => useQuery({ queryKey: ["webhooks", org], enabled: !!org, queryFn: () => get<{ items: Webhook[] }>(`${base(org)}/webhooks`).then((r) => r.items) });
export const useDeliveries = (org: string, id: string | undefined) => useQuery({ queryKey: ["webhooks", org, "deliveries", id], enabled: !!org && !!id, queryFn: () => get<{ items: WebhookDelivery[] }>(`${base(org)}/webhooks/${id}/deliveries`).then((r) => r.items) });
export function useWebhookMutations(org: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["webhooks", org] });
  return {
    create: useMutation({ mutationFn: (b: { url: string; events: WebhookEventKind[] }) => post<{ webhook: Webhook; secret: string }>(`${base(org)}/webhooks`, b), onSuccess: done }),
    update: useMutation({ mutationFn: ({ id, ...b }: { id: string; enabled?: boolean; events?: WebhookEventKind[] }) => patch<Webhook>(`${base(org)}/webhooks/${id}`, b), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`${base(org)}/webhooks/${id}`), onSuccess: done }),
    test: useMutation({ mutationFn: (id: string) => post<WebhookDelivery>(`${base(org)}/webhooks/${id}/test`), onSuccess: done }),
  };
}

export const useProtection = (org: string) => useQuery({ queryKey: ["protection", org], enabled: !!org, queryFn: () => get<Protection>(`${base(org)}/protection`) });
export function useSetProtection(org: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (b: { mode: Protection["mode"]; password?: string; shareable_links: boolean }) => put<Protection>(`${base(org)}/protection`, b), onSuccess: (p) => qc.setQueryData(["protection", org], p) });
}
export const useProjectProtection = (org: string, projectId: string, enabled = true) => useQuery({ queryKey: ["protection", org, projectId], enabled: !!org && !!projectId && enabled, queryFn: () => get<ProjectProtection>(`${base(org)}/projects/${projectId}/protection`) });
export function useSetProjectProtection(org: string, projectId: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (b: { mode: ProjectProtection["mode"]; password?: string; trusted_ips?: string[] }) => put<ProjectProtection>(`${base(org)}/projects/${projectId}/protection`, b), onSuccess: (p) => qc.setQueryData(["protection", org, projectId], p) });
}

/** Deleting something big: the team, or a project with all its services. */
export function useDeleteOrg(org: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (confirm: string) => post(`${base(org)}/delete`, { confirm }), onSuccess: () => qc.invalidateQueries({ queryKey: meQuery.queryKey }) });
}
export function useDeleteProject(org: string, projectId: string) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (confirm: string) => post(`${base(org)}/projects/${projectId}/delete`, { confirm }), onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["projects", org] }), qc.invalidateQueries({ queryKey: ["service-envs", org] })]) });
}
