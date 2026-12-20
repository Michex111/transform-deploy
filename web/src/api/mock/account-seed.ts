import type { Identity, Invite, Invoice, NotificationPrefs, PaymentMethod, PersonalToken, Protection, ProjectProtection, SpendSettings, Webhook, WebhookDelivery } from "../types";

/** What the mock keeps for the signed-in person (tokens, invitations, linked logins), and for billing, webhooks and protection. */
export interface AccountDb {
  tokens: (PersonalToken & { value: string })[];
  invites: Invite[];
  identities: Identity[];
  prefs: NotificationPrefs;
  billing: { email: string; payment_method: PaymentMethod | null; renews_at: string | null; interval: "month" | "year" };
  spend: Omit<SpendSettings, "spent_cents">;
  invoices: Invoice[];
  webhooks: (Webhook & { secret: string })[];
  deliveries: Record<string, WebhookDelivery[]>;
  protection: { mode: Protection["mode"]; password: string | null; shareable_links: boolean };
  projectProtection: Record<string, { mode: ProjectProtection["mode"]; password: string | null }>;
  next: number;
}

/** Monthly price per team, in cents, and what a month costs when paid for the year (two months free). */
export const CATALOG = [
  { plan: "hobby", name: "Hobby", price_cents: 0, annual_price_cents: 0 },
  { plan: "team", name: "Pro", price_cents: 1200, annual_price_cents: 1000 },
  { plan: "scale", name: "Scale", price_cents: 4900, annual_price_cents: 4083 },
] as const;

export function seedAccount(ago: (min: number) => string, ahead: (min: number) => string): AccountDb {
  const inv = (n: number, daysAgo: number): Invoice => ({ id: `inv-${n}`, number: `TRF-2026-${String(n).padStart(4, "0")}`, date: ago(60 * 24 * daysAgo), amount_cents: 1200, status: "paid", pdf_url: `/api/v1/orgs/acme/invoices/inv-${n}/pdf` });
  const hook: Webhook & { secret: string } = {
    id: "wh-1", url: "https://example.com/hooks/transform", events: ["deploy.failed", "deploy.succeeded"], enabled: true, created_at: ago(60 * 24 * 11), secret_hint: "9f3a",
    secret: "whsec_seedseedseedseedseedseedseed9f3a",
  };
  const deliveries: WebhookDelivery[] = [
    { id: "dl-2", event: "deploy.succeeded", status: 200, ms: 143, at: ago(60 * 5), ok: true },
    { id: "dl-1", event: "deploy.failed", status: 500, ms: 612, at: ago(60 * 27), ok: false },
  ];
  return {
    tokens: [{ id: "pt-1", name: "laptop", scope: "full", hint: "c4d1", created_at: ago(60 * 24 * 20), last_used_at: ago(120), expires_at: null, value: "trf_pat_seedseedseedseedseedseedseedc4d1" }],
    invites: [{ id: "iv-1", org: { slug: "globex", name: "Globex" }, role: "developer", invited_by: "Grace Hopper", created_at: ago(60 * 30) }],
    identities: [{ provider: "github", label: "ada-l", linked_at: ago(60 * 24 * 90) }, { provider: "email", label: "ada@example.com", linked_at: ago(60 * 24 * 90) }],
    prefs: { deploy_failed: { in_app: true, email: true }, alert_fired: { in_app: true, email: true }, usage_80: { in_app: true, email: true }, invite: { in_app: true, email: false } },
    billing: { email: "ada@example.com", payment_method: { brand: "Visa", last4: "4242", exp_month: 12, exp_year: 2029 }, renews_at: ahead(60 * 24 * 12), interval: "month" },
    spend: { limit_cents: null, alerts: [75, 100], pause_at_limit: false },
    invoices: [inv(3, 18), inv(2, 48), inv(1, 78)],
    webhooks: [hook],
    deliveries: { "wh-1": deliveries },
    protection: { mode: "off", password: null, shareable_links: true },
    projectProtection: {},
    next: 4,
  };
}
