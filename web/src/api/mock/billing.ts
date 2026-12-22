/** Team billing, spend limit, invoices, webhooks, deployment protection, and deleting a team or a project. */
import type { Billing, WebhookEventKind } from "../types";
import { CATALOG } from "./account-seed";
import { db } from "./data";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";
const ALNUM = "abcdefghijklmnopqrstuvwxyz0123456789";
const rand = (n: number) => Array.from({ length: n }, () => ALNUM[Math.floor(Math.random() * ALNUM.length)]).join("");
const nowIso = () => new Date().toISOString();
const acct = () => db.account;
const catalogOf = (id: string) => CATALOG.find((c) => c.plan === id);

export const WEBHOOK_EVENTS: WebhookEventKind[] = ["deploy.started", "deploy.succeeded", "deploy.failed", "instance.restarted", "service.sleeping", "service.woke", "alert.fired", "alert.resolved", "usage.threshold", "member.added", "member.removed"];

// -- billing ---------------------------------------------------------------------------------------------------------------------
function billingView(): Billing {
  const c = catalogOf(db.planId) ?? CATALOG[0];
  const paid = c.price_cents > 0;
  const yearly = acct().billing.interval === "year";
  const pm = acct().billing.payment_method ?? undefined;
  return {
    plan: db.planId, plan_name: db.plans.find((p) => p.id === db.planId)?.name ?? c.name, price_cents: yearly ? c.annual_price_cents : c.price_cents, interval: paid ? acct().billing.interval : "month",
    renews_at: paid ? acct().billing.renews_at : null, billing_email: acct().billing.email, ...(paid && pm ? { payment_method: pm } : {}),
    catalog: CATALOG.map((x) => ({ plan: x.plan, name: db.plans.find((p) => p.id === x.plan)?.name ?? x.name, price_cents: x.price_cents, annual_price_cents: x.annual_price_cents })),
  };
}
route("GET", `${O}/billing`, () => needs("admin") ?? json(billingView()));
route("PATCH", `${O}/billing`, ({ body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  const email = String((body as { billing_email?: string } | undefined)?.billing_email ?? "").trim();
  if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(email)) return problem(422, "Bad email", "Enter an address like billing@example.com.");
  acct().billing.email = email;
  audit("billing.email", "org", db.org.id, {});
  return json(billingView());
});
route("POST", `${O}/billing/checkout`, ({ p, body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  const { plan, interval } = (body ?? {}) as { plan?: string; interval?: string };
  const c = CATALOG.find((x) => x.plan === plan && x.price_cents > 0);
  if (!c) return problem(422, "Bad plan", "Choose a paid plan.");
  if (interval !== "month" && interval !== "year") return problem(422, "Bad interval", "Pay by the month or by the year.");
  if (db.planId === c.plan && acct().billing.interval === interval) return problem(409, "Already on it", `This team is already on ${c.name}.`);
  // Stands in for the hosted checkout and the provider's webhook that follows it.
  const from = db.planId;
  db.planId = c.plan;
  acct().billing.interval = interval;
  acct().billing.payment_method ??= { brand: "Visa", last4: "4242", exp_month: 12, exp_year: 2029 };
  acct().billing.renews_at = new Date(Date.now() + (interval === "year" ? 365 : 30) * 86_400_000).toISOString();
  const n = acct().invoices.length + 1;
  acct().invoices.unshift({ id: `inv-${n}`, number: `TRF-2026-${String(n).padStart(4, "0")}`, date: nowIso(), amount_cents: interval === "year" ? c.annual_price_cents * 12 : c.price_cents, status: "paid", pdf_url: `/api/v1/orgs/acme/invoices/inv-${n}/pdf` });
  audit("billing.plan_changed", "org", db.org.id, { from, to: c.plan, interval });
  return json({ url: `/${p[0]}/settings/billing?checkout=success` });
});
route("POST", `${O}/billing/portal`, ({ p }) => needs("owner") ?? json({ url: `/${p[0]}/settings/billing?portal=1` }));
route("POST", `${O}/billing/cancel`, () => {
  const deny = needs("owner");
  if (deny) return deny;
  if (db.planId === "hobby") return problem(409, "Nothing to cancel", "This team is on Hobby.");
  const from = db.planId;
  db.planId = "hobby";
  audit("billing.plan_changed", "org", db.org.id, { from, to: "hobby" });
  return json(billingView());
});
const SPEND_ALERTS = [50, 75, 100];
route("GET", `${O}/billing/spend`, () => needs("admin") ?? json({ ...acct().spend, spent_cents: db.planId === "hobby" ? 0 : 340 }));
route("PUT", `${O}/billing/spend`, ({ body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  if (db.planId === "hobby") return problem(402, "Not in this plan", "Hobby has no paid usage, so there is nothing to limit. Spend management is part of Pro.");
  const b = (body ?? {}) as { limit_cents?: number | null; alerts?: number[]; pause_at_limit?: boolean };
  if (b.limit_cents !== null && (!Number.isInteger(b.limit_cents) || b.limit_cents! < 100)) return problem(422, "Bad limit", "The limit is at least $1, or no limit.");
  if (!Array.isArray(b.alerts) || b.alerts.some((a) => !SPEND_ALERTS.includes(a))) return problem(422, "Bad alerts", "Alerts are at 50, 75 and 100 percent.");
  if (typeof b.pause_at_limit !== "boolean") return problem(422, "Bad request", "pause_at_limit is true or false.");
  if (b.pause_at_limit && b.limit_cents === null) return problem(422, "No limit to pause at", "Set a limit first, or turn pausing off.");
  acct().spend = { limit_cents: b.limit_cents ?? null, alerts: [...new Set(b.alerts)].sort((a, c) => a - c) as (50 | 75 | 100)[], pause_at_limit: b.pause_at_limit };
  audit("billing.spend", "org", db.org.id, { limit_cents: b.limit_cents });
  return json({ ...acct().spend, spent_cents: 340 });
});
route("GET", `${O}/invoices`, () => needs("admin") ?? json({ items: [...acct().invoices].sort((a, b) => b.date.localeCompare(a.date)) }));
route("GET", `${O}/invoices/{id}/pdf`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const inv = acct().invoices.find((i) => i.id === p[1]);
  if (!inv) return problem(404, "Invoice not found");
  return new Response(`%PDF-1.4\n% Invoice ${inv.number}\n`, { headers: { "Content-Type": "application/pdf" } });
});

// -- webhooks --------------------------------------------------------------------------------------------------------------------
const hookView = ({ secret, ...h }: (typeof db.account.webhooks)[number]) => {
  void secret;
  const last = (acct().deliveries[h.id] ?? [])[0];
  return { ...h, ...(last ? { last_delivery: last } : { last_delivery: undefined }) };
};
const badEvents = (e: unknown) => !Array.isArray(e) || e.length === 0 || e.some((x) => !WEBHOOK_EVENTS.includes(x as WebhookEventKind));
const hookById = (id?: string) => acct().webhooks.find((h) => h.id === id);
route("GET", `${O}/webhooks`, () => needs("admin") ?? json({ items: acct().webhooks.map(hookView) }));
route("POST", `${O}/webhooks`, ({ body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const b = (body ?? {}) as { url?: string; events?: unknown };
  let u: URL | undefined;
  try { u = new URL(b.url ?? ""); } catch { /* handled below */ }
  if (!u || u.protocol !== "https:") return problem(422, "Bad URL", "Use an https URL, like https://example.com/hooks/transform.");
  if (badEvents(b.events)) return problem(422, "Pick events", "Choose at least one event.");
  if (acct().webhooks.length >= 10) return problem(409, "Limit reached", "An organization may have 10 webhooks.");
  const secret = `whsec_${rand(32)}`;
  const h = { id: `wh-${acct().next++}`, url: u.toString(), events: b.events as WebhookEventKind[], enabled: true, created_at: nowIso(), secret_hint: secret.slice(-4), secret };
  acct().webhooks.push(h);
  audit("webhook.create", "webhook", h.id, { url: h.url });
  return json({ webhook: hookView(h), secret }, 201);
});
route("PATCH", `${O}/webhooks/{id}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const h = hookById(p[1]);
  if (!h) return problem(404, "Webhook not found");
  const b = (body ?? {}) as { enabled?: boolean; events?: unknown };
  if (b.enabled === undefined && b.events === undefined) return problem(422, "Nothing to change", "Send enabled, events, or both.");
  if (b.events !== undefined && badEvents(b.events)) return problem(422, "Pick events", "Choose at least one event.");
  if (typeof b.enabled === "boolean") h.enabled = b.enabled;
  if (b.events !== undefined) h.events = b.events as WebhookEventKind[];
  return json(hookView(h));
});
route("DELETE", `${O}/webhooks/{id}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!hookById(p[1])) return problem(404, "Webhook not found");
  acct().webhooks = acct().webhooks.filter((h) => h.id !== p[1]);
  delete acct().deliveries[p[1]!];
  audit("webhook.delete", "webhook", p[1]!, {});
  return empty();
});
route("POST", `${O}/webhooks/{id}/test`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const h = hookById(p[1]);
  if (!h) return problem(404, "Webhook not found");
  const fails = new URL(h.url).hostname.includes("fail"); // an address that contains "fail" answers 500, so the failed state can be seen
  const list = (acct().deliveries[h.id] ??= []);
  const d = { id: `dl-${acct().next++}`, event: "ping", status: fails ? 500 : 200, ms: 90 + (list.length * 17) % 120, at: nowIso(), ok: !fails };
  list.unshift(d);
  return json(d, 201);
});
route("GET", `${O}/webhooks/{id}/deliveries`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!hookById(p[1])) return problem(404, "Webhook not found");
  return json({ items: (acct().deliveries[p[1]!] ?? []).slice(0, 10) });
});

// -- deployment protection -----------------------------------------------------------------------------------------------------------
const MODES = ["off", "members", "password"];
const protView = () => ({ mode: acct().protection.mode, password_set: acct().protection.password !== null, shareable_links: acct().protection.shareable_links });
const passwordBad = (pw: unknown) => typeof pw !== "string" || pw.length < 8 || pw.length > 64;
route("GET", `${O}/protection`, () => needs("admin") ?? json(protView()));
route("PUT", `${O}/protection`, ({ body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  const b = (body ?? {}) as { mode?: string; password?: string; shareable_links?: boolean };
  if (!MODES.includes(b.mode ?? "")) return problem(422, "Bad mode", "Protection is off, members or password.");
  if (b.mode !== "off" && !limitsNow().deployment_protection) return problem(402, "Not in this plan", "Deployment protection is part of Pro.");
  if (typeof b.shareable_links !== "boolean") return problem(422, "Bad request", "shareable_links is true or false.");
  if (b.mode === "password") {
    if (b.password === undefined && acct().protection.password === null) return problem(422, "Password needed", "Choose a password of 8 to 64 characters.");
    if (b.password !== undefined && passwordBad(b.password)) return problem(422, "Bad password", "A password has 8 to 64 characters.");
  }
  acct().protection = { mode: b.mode as "off" | "members" | "password", password: b.mode === "password" ? (b.password ?? acct().protection.password) : null, shareable_links: b.shareable_links };
  audit("protection.set", "org", db.org.id, { mode: b.mode });
  return json(protView());
});
const projectProt = (id: string) => acct().projectProtection[id] ?? { mode: "inherit" as const, password: null };
/** Trusted addresses and the bypass secret of each project (kept apart from the mode, as the server's columns are). */
const extra = (id: string) => (db.protectionExtra[id] ??= { trusted_ips: [], bypass: false });
const projectView = (id: string) => ({ mode: projectProt(id).mode, password_set: projectProt(id).password !== null, bypass_set: extra(id).bypass, trusted_ips: extra(id).trusted_ips });
route("GET", `${O}/projects/{id}/protection`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!db.projects.some((x) => x.id === p[1])) return problem(404, "Project not found");
  return json(projectView(p[1]!));
});
route("PUT", `${O}/projects/{id}/protection`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!db.projects.some((x) => x.id === p[1])) return problem(404, "Project not found");
  const b = (body ?? {}) as { mode?: string; password?: string; trusted_ips?: string[] };
  const bad = b.trusted_ips?.find((ip) => !/^[0-9a-fA-F.:]+(\/\d{1,3})?$/.test(ip) || ip.endsWith("/0"));
  if (bad) return problem(422, "Bad address", `${bad} is not an address or a range such as 203.0.113.0/24.`);
  if (!["inherit", ...MODES].includes(b.mode ?? "")) return problem(422, "Bad mode", "Protection is inherit, off, members or password.");
  if (b.mode !== "inherit" && b.mode !== "off" && !limitsNow().deployment_protection) return problem(402, "Not in this plan", "Deployment protection is part of Pro.");
  const prev = projectProt(p[1]!);
  if (b.mode === "password") {
    if (b.password === undefined && prev.password === null) return problem(422, "Password needed", "Choose a password of 8 to 64 characters.");
    if (b.password !== undefined && passwordBad(b.password)) return problem(422, "Bad password", "A password has 8 to 64 characters.");
  }
  acct().projectProtection[p[1]!] = { mode: b.mode as "inherit" | "off" | "members" | "password", password: b.mode === "password" ? (b.password ?? prev.password) : null };
  if (b.trusted_ips) extra(p[1]!).trusted_ips = b.trusted_ips;
  return json(projectView(p[1]!));
});

route("POST", `${O}/projects/{id}/protection/bypass`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  extra(p[1]!).bypass = true;
  return json({ secret: `tfb_mock_${Math.random().toString(36).slice(2, 14)}` }, 201);
});
route("DELETE", `${O}/projects/{id}/protection/bypass`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  extra(p[1]!).bypass = false;
  return empty();
});
route("POST", `${O}/projects/{id}/protection/links`, ({ body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const { host, hours = 24 } = (body ?? {}) as { host?: string; hours?: number };
  if (!host) return problem(422, "Host needed", "Choose a deployment address.");
  return json({ url: `https://${host}/?_transform_link=mock`, expires_at: new Date(Date.now() + hours * 3_600_000).toISOString() }, 201);
});

// -- deleting a project, deleting a team ----------------------------------------------------------------------------------------------
route("POST", `${O}/projects/{id}/delete`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const pr = db.projects.find((x) => x.id === p[1]);
  if (!pr) return problem(404, "Project not found");
  const name = pr.full_name.split("/")[1] ?? pr.full_name;
  if ((body as { confirm?: string } | undefined)?.confirm !== name) return problem(400, "Not confirmed", `Type the project name, ${name}, to confirm.`);
  for (const se of db.serviceEnvs[pr.id] ?? []) {
    delete db.deployments[se.id];
    delete db.env[se.id];
    delete db.domains[se.id];
    delete db.settingOverrides[se.id];
    delete db.wakes[se.id];
  }
  delete db.serviceEnvs[pr.id];
  delete db.environments[pr.id];
  delete acct().projectProtection[pr.id];
  db.projects = db.projects.filter((x) => x !== pr);
  for (const r of db.repos) if (r.project_id === pr.id) r.project_id = null;
  for (const s of db.blob.stores) s.connections = s.connections.filter((c) => c.project_id !== pr.id);
  audit("project.delete", "project", pr.id, { repo: pr.full_name });
  return empty();
});
route("POST", `${O}/delete`, ({ p, body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  if ((body as { confirm?: string } | undefined)?.confirm !== p[0]) return problem(400, "Not confirmed", `Type the team's slug, ${p[0]}, to confirm.`);
  db.me.orgs = db.me.orgs.filter((o) => o.org.slug !== p[0]);
  if (db.me.default_org === p[0]) db.me.default_org = null;
  return empty();
});
