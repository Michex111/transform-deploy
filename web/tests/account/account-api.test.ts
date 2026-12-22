import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import type { Billing, Identity, Invite, Invoice, Me, PersonalToken, ProjectProtection, Protection, SpendSettings, Webhook, WebhookDelivery } from "@/api/types";

const O = "/api/v1/orgs/acme";
const json = async <T,>(r: Response) => (await r.json()) as T;
const problemOf = async (r: Response) => json<{ title: string; detail?: string }>(r);

beforeEach(() => {
  localStorage.setItem("mock_session", "1");
  resetMock();
  setMockRole("owner");
});

describe("mock account", () => {
  it("the default team is one of yours", async () => {
    expect((await mockFetch("PATCH", "/api/v1/me", { default_org: "nope" })).status).toBe(422);
    const me = await json<Me>(await mockFetch("PATCH", "/api/v1/me", { default_org: "acme" }));
    expect(me.default_org).toBe("acme");
    expect((await json<Me>(await mockFetch("GET", "/api/v1/me"))).default_org).toBe("acme");
    expect((await json<Me>(await mockFetch("PATCH", "/api/v1/me", { default_org: null }))).default_org).toBeNull();
  });

  it("deleting the account asks for the username, and refuses while you own a team with others in it", async () => {
    expect((await mockFetch("DELETE", "/api/v1/me", { confirm: "x" })).status).toBe(400);
    const r = await mockFetch("DELETE", "/api/v1/me", { confirm: "ada" });
    expect(r.status).toBe(409);
    expect((await problemOf(r)).title).toBe("You own a team");
    setMockRole("developer");
    expect((await mockFetch("DELETE", "/api/v1/me", { confirm: "ada" })).status).toBe(204);
    expect(localStorage.getItem("mock_session")).toBeNull();
  });

  it("a personal token's value is returned once, as trf_pat_ and 32 characters; the list has only the last four", async () => {
    const r = await mockFetch("POST", "/api/v1/me/tokens", { name: "ci", scope: "acme", expires_in_days: 30 });
    expect(r.status).toBe(201);
    const made = await json<{ token: PersonalToken; value: string }>(r);
    expect(made.value).toMatch(/^trf_pat_[A-Za-z0-9]{32}$/);
    expect(made.token).toMatchObject({ name: "ci", scope: "acme", hint: made.value.slice(-4) });
    expect(Date.parse(made.token.expires_at!)).toBeGreaterThan(Date.now() + 29 * 86_400_000);
    const list = await json<{ items: PersonalToken[] }>(await mockFetch("GET", "/api/v1/me/tokens"));
    expect(list.items.map((t) => t.name)).toEqual(["laptop", "ci"]);
    expect(JSON.stringify(list)).not.toContain(made.value);
  });

  it("validates a token's name, scope and expiry", async () => {
    expect((await mockFetch("POST", "/api/v1/me/tokens", { name: " " })).status).toBe(422);
    expect((await mockFetch("POST", "/api/v1/me/tokens", { name: "x", scope: "globex" })).status).toBe(422);
    expect((await mockFetch("POST", "/api/v1/me/tokens", { name: "x", expires_in_days: 0 })).status).toBe(422);
    expect((await mockFetch("POST", "/api/v1/me/tokens", { name: "x", expires_in_days: null })).status).toBe(201);
  });

  it("revoking a token removes it", async () => {
    expect((await mockFetch("DELETE", "/api/v1/me/tokens/pt-1")).status).toBe(204);
    expect((await json<{ items: PersonalToken[] }>(await mockFetch("GET", "/api/v1/me/tokens"))).items).toEqual([]);
    expect((await mockFetch("DELETE", "/api/v1/me/tokens/pt-1")).status).toBe(404);
  });

  it("accepting an invitation makes you a member with its role; declining just removes it", async () => {
    expect((await json<{ items: Invite[] }>(await mockFetch("GET", "/api/v1/me/invites"))).items).toHaveLength(1);
    const me = await json<Me>(await mockFetch("POST", "/api/v1/invites/iv-1/accept", {}));
    expect(me.orgs.map((o) => `${o.org.slug}:${o.role}`)).toEqual(["acme:owner", "globex:developer"]);
    expect((await json<{ items: Invite[] }>(await mockFetch("GET", "/api/v1/me/invites"))).items).toEqual([]);
    expect((await mockFetch("POST", "/api/v1/invites/iv-1/accept", {})).status).toBe(404);
  });

  it("declining an invitation", async () => {
    expect((await mockFetch("POST", "/api/v1/invites/iv-1/decline", {})).status).toBe(204);
    expect((await mockFetch("POST", "/api/v1/invites/iv-1/decline", {})).status).toBe(404);
    expect(db.me.orgs).toHaveLength(1);
  });

  it("sign-in methods: link one, unlink one, never the last", async () => {
    const list = async () => json<{ items: Identity[]; available: string[] }>(await mockFetch("GET", "/api/v1/me/identities"));
    expect((await list()).available).toEqual(["google"]);
    expect((await mockFetch("POST", "/api/v1/me/identities/google", {})).status).toBe(200);
    expect((await mockFetch("POST", "/api/v1/me/identities/google", {})).status).toBe(409);
    expect((await mockFetch("POST", "/api/v1/me/identities/myspace", {})).status).toBe(404);
    expect((await mockFetch("DELETE", "/api/v1/me/identities/github")).status).toBe(204);
    expect((await mockFetch("DELETE", "/api/v1/me/identities/email")).status).toBe(204);
    const last = await mockFetch("DELETE", "/api/v1/me/identities/google");
    expect(last.status).toBe(409);
    expect((await list()).items.map((i) => i.provider)).toEqual(["google"]);
    expect((await mockFetch("DELETE", "/api/v1/me/identities/github")).status).toBe(404);
  });

  it("notification preferences round-trip and must be complete", async () => {
    const got = await json<{ prefs: Record<string, { in_app: boolean; email: boolean }> }>(await mockFetch("GET", "/api/v1/me/notification-prefs"));
    expect(Object.keys(got.prefs)).toEqual(["deploy_failed", "alert_fired", "usage_80", "invite"]);
    const next = { ...got.prefs, deploy_failed: { in_app: true, email: false } };
    expect((await mockFetch("PUT", "/api/v1/me/notification-prefs", { prefs: next })).status).toBe(200);
    expect((await json<typeof got>(await mockFetch("GET", "/api/v1/me/notification-prefs"))).prefs.deploy_failed).toEqual({ in_app: true, email: false });
    expect((await mockFetch("PUT", "/api/v1/me/notification-prefs", { prefs: { deploy_failed: { in_app: true, email: true } } })).status).toBe(422);
  });
});

describe("mock billing", () => {
  it("shows the plan, the catalog, and a card only while paying", async () => {
    const b = await json<Billing>(await mockFetch("GET", `${O}/billing`));
    expect(b).toMatchObject({ plan: "team", plan_name: "Pro", price_cents: 1200, interval: "month", billing_email: "ada@example.com" });
    expect(b.payment_method).toMatchObject({ brand: "Visa", last4: "4242" });
    expect(b.catalog.map((c) => [c.name, c.price_cents])).toEqual([["Hobby", 0], ["Pro", 1200], ["Scale", 4900]]);
    db.planId = "hobby";
    const h = await json<Billing>(await mockFetch("GET", `${O}/billing`));
    expect(h).toMatchObject({ plan_name: "Hobby", price_cents: 0, renews_at: null });
    expect(h.payment_method).toBeUndefined();
  });

  it("billing needs an admin to read and an owner to change", async () => {
    setMockRole("developer");
    expect((await mockFetch("GET", `${O}/billing`)).status).toBe(403);
    setMockRole("admin");
    expect((await mockFetch("GET", `${O}/billing`)).status).toBe(200);
    expect((await mockFetch("PATCH", `${O}/billing`, { billing_email: "a@b.co" })).status).toBe(403);
    expect((await mockFetch("POST", `${O}/billing/checkout`, { plan: "scale", interval: "month" })).status).toBe(403);
  });

  it("the billing email must look like one", async () => {
    expect((await mockFetch("PATCH", `${O}/billing`, { billing_email: "nope" })).status).toBe(422);
    expect((await json<Billing>(await mockFetch("PATCH", `${O}/billing`, { billing_email: "money@acme.dev" }))).billing_email).toBe("money@acme.dev");
  });

  it("checkout from Hobby changes the plan, bills it, and returns to the billing page", async () => {
    db.planId = "hobby";
    db.account.billing.payment_method = null;
    const r = await mockFetch("POST", `${O}/billing/checkout`, { plan: "team", interval: "year" });
    expect(await json(r)).toEqual({ url: "/acme/settings/billing?checkout=success" });
    expect(db.planId).toBe("team");
    const b = await json<Billing>(await mockFetch("GET", `${O}/billing`));
    expect(b).toMatchObject({ plan: "team", interval: "year", price_cents: 1000 });
    expect(b.payment_method).toBeDefined();
    const inv = (await json<{ items: Invoice[] }>(await mockFetch("GET", `${O}/invoices`))).items;
    expect(inv[0]).toMatchObject({ amount_cents: 12000, status: "paid" });
    expect(inv).toHaveLength(4);
    expect((await json<{ plan: { id: string } }>(await mockFetch("GET", `${O}/plan`))).plan.id).toBe("team");
  });

  it("checkout refuses a bad plan, a bad interval and the plan you are on", async () => {
    expect((await mockFetch("POST", `${O}/billing/checkout`, { plan: "hobby", interval: "month" })).status).toBe(422);
    expect((await mockFetch("POST", `${O}/billing/checkout`, { plan: "team", interval: "week" })).status).toBe(422);
    expect((await mockFetch("POST", `${O}/billing/checkout`, { plan: "team", interval: "month" })).status).toBe(409);
  });

  it("cancelling goes back to Hobby at once; on Hobby there is nothing to cancel", async () => {
    expect((await json<Billing>(await mockFetch("POST", `${O}/billing/cancel`, {}))).plan).toBe("hobby");
    expect(db.planId).toBe("hobby");
    expect((await mockFetch("POST", `${O}/billing/cancel`, {})).status).toBe(409);
  });

  it("the portal link is for owners", async () => {
    expect(await json(await mockFetch("POST", `${O}/billing/portal`, {}))).toEqual({ url: "/acme/settings/billing?portal=1" });
    setMockRole("admin");
    expect((await mockFetch("POST", `${O}/billing/portal`, {})).status).toBe(403);
  });

  it("spend limit: validated, saved, and not on Hobby", async () => {
    const put = (b: object) => mockFetch("PUT", `${O}/billing/spend`, b);
    expect((await put({ limit_cents: 50, alerts: [75], pause_at_limit: false })).status).toBe(422);
    expect((await put({ limit_cents: 2000, alerts: [10], pause_at_limit: false })).status).toBe(422);
    expect((await put({ limit_cents: null, alerts: [75], pause_at_limit: true })).status).toBe(422);
    const ok = await json<SpendSettings>(await put({ limit_cents: 5000, alerts: [100, 50, 50], pause_at_limit: true }));
    expect(ok).toEqual({ limit_cents: 5000, alerts: [50, 100], pause_at_limit: true, spent_cents: 340 });
    expect(await json(await mockFetch("GET", `${O}/billing/spend`))).toEqual(ok);
    db.planId = "hobby";
    expect((await put({ limit_cents: 5000, alerts: [], pause_at_limit: false })).status).toBe(402);
  });

  it("invoices come newest first, with a PDF each", async () => {
    const items = (await json<{ items: Invoice[] }>(await mockFetch("GET", `${O}/invoices`))).items;
    expect(items.map((i) => i.number)).toEqual(["TRF-2026-0003", "TRF-2026-0002", "TRF-2026-0001"]);
    const pdf = await mockFetch("GET", items[0]!.pdf_url);
    expect(pdf.headers.get("Content-Type")).toBe("application/pdf");
    expect((await mockFetch("GET", `${O}/invoices/nope/pdf`)).status).toBe(404);
    setMockRole("developer");
    expect((await mockFetch("GET", `${O}/invoices`)).status).toBe(403);
  });
});

describe("mock webhooks", () => {
  const create = (b: object = {}) => mockFetch("POST", `${O}/webhooks`, { url: "https://example.org/h", events: ["deploy.failed"], ...b });

  it("creating one returns the signing secret once; the list has a hint and the last delivery", async () => {
    const r = await create();
    expect(r.status).toBe(201);
    const made = await json<{ webhook: Webhook; secret: string }>(r);
    expect(made.secret).toMatch(/^whsec_[a-z0-9]{32}$/);
    expect(made.webhook).toMatchObject({ enabled: true, secret_hint: made.secret.slice(-4), events: ["deploy.failed"] });
    const list = (await json<{ items: Webhook[] }>(await mockFetch("GET", `${O}/webhooks`))).items;
    expect(list.map((h) => h.id)).toEqual(["wh-1", made.webhook.id]);
    expect(list[0]!.last_delivery).toMatchObject({ status: 200, ok: true });
    expect(JSON.stringify(list)).not.toContain(made.secret);
  });

  it("needs an https URL, known events, and at most ten", async () => {
    expect((await create({ url: "http://example.org/h" })).status).toBe(422);
    expect((await create({ url: "nope" })).status).toBe(422);
    expect((await create({ events: [] })).status).toBe(422);
    expect((await create({ events: ["deploy.exploded"] })).status).toBe(422);
    for (let i = 0; i < 9; i++) expect((await create()).status).toBe(201);
    expect((await create()).status).toBe(409);
  });

  it("is for admins", async () => {
    setMockRole("developer");
    expect((await mockFetch("GET", `${O}/webhooks`)).status).toBe(403);
    expect((await create()).status).toBe(403);
    expect((await mockFetch("DELETE", `${O}/webhooks/wh-1`)).status).toBe(403);
  });

  it("can be switched off, retargeted and deleted", async () => {
    expect((await json<Webhook>(await mockFetch("PATCH", `${O}/webhooks/wh-1`, { enabled: false }))).enabled).toBe(false);
    expect((await json<Webhook>(await mockFetch("PATCH", `${O}/webhooks/wh-1`, { events: ["alert.fired"] }))).events).toEqual(["alert.fired"]);
    expect((await mockFetch("PATCH", `${O}/webhooks/wh-1`, {})).status).toBe(422);
    expect((await mockFetch("PATCH", `${O}/webhooks/wh-1`, { events: [] })).status).toBe(422);
    expect((await mockFetch("DELETE", `${O}/webhooks/wh-1`)).status).toBe(204);
    expect((await mockFetch("DELETE", `${O}/webhooks/wh-1`)).status).toBe(404);
  });

  it("a test send records a ping delivery; an address with 'fail' in it answers 500", async () => {
    const ok = await json<WebhookDelivery>(await mockFetch("POST", `${O}/webhooks/wh-1/test`, {}));
    expect(ok).toMatchObject({ event: "ping", status: 200, ok: true });
    const bad = await json<{ webhook: Webhook }>(await create({ url: "https://fail.example.org/h" }));
    const d = await json<WebhookDelivery>(await mockFetch("POST", `${O}/webhooks/${bad.webhook.id}/test`, {}));
    expect(d).toMatchObject({ status: 500, ok: false });
    const log = (await json<{ items: WebhookDelivery[] }>(await mockFetch("GET", `${O}/webhooks/wh-1/deliveries`))).items;
    expect(log[0]!.id).toBe(ok.id);
    expect(log.length).toBeLessThanOrEqual(10);
    expect((await mockFetch("POST", `${O}/webhooks/nope/test`, {})).status).toBe(404);
  });
});

describe("mock protection", () => {
  const put = (b: object) => mockFetch("PUT", `${O}/protection`, { shareable_links: true, ...b });

  it("starts off; members-only and password need Pro", async () => {
    expect(await json(await mockFetch("GET", `${O}/protection`))).toEqual({ mode: "off", password_set: false, shareable_links: true });
    db.planId = "hobby";
    expect((await put({ mode: "members" })).status).toBe(402);
    expect((await put({ mode: "off" })).status).toBe(200);
  });

  it("a password is needed, 8 to 64 characters, and is never returned", async () => {
    expect((await put({ mode: "password" })).status).toBe(422);
    expect((await put({ mode: "password", password: "short" })).status).toBe(422);
    const ok = await json<Protection>(await put({ mode: "password", password: "correct horse" }));
    expect(ok).toEqual({ mode: "password", password_set: true, shareable_links: true });
    expect(JSON.stringify(ok)).not.toContain("correct");
    expect((await put({ mode: "password", shareable_links: false })).status).toBe(200); // keeps the one it has
    expect((await put({ mode: "members" })).status).toBe(200);
    expect((await json<Protection>(await mockFetch("GET", `${O}/protection`))).password_set).toBe(false); // leaving password mode forgets it
  });

  it("owners set it, admins read it", async () => {
    setMockRole("admin");
    expect((await mockFetch("GET", `${O}/protection`)).status).toBe(200);
    expect((await put({ mode: "members" })).status).toBe(403);
    expect((await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "members" })).status).toBe(200);
  });

  it("a project follows the team until it says otherwise", async () => {
    expect(await json(await mockFetch("GET", `${O}/projects/p-1/protection`))).toEqual({ mode: "inherit", password_set: false, bypass_set: false, trusted_ips: [] });
    expect((await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "password" })).status).toBe(422);
    const r = await json<ProjectProtection>(await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "password", password: "hunter2hunter2" }));
    expect(r).toEqual({ mode: "password", password_set: true, bypass_set: false, trusted_ips: [] });
    expect((await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "sometimes" })).status).toBe(422);
    expect((await mockFetch("GET", `${O}/projects/nope/protection`)).status).toBe(404);
    db.planId = "hobby";
    expect((await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "members" })).status).toBe(402);
    expect((await mockFetch("PUT", `${O}/projects/p-1/protection`, { mode: "inherit" })).status).toBe(200);
  });
});

describe("mock deleting", () => {
  it("deleting a project asks for its name and takes its services, deployments and variables with it", async () => {
    expect((await mockFetch("POST", `${O}/projects/p-1/delete`, { confirm: "wrong" })).status).toBe(400);
    expect(db.serviceEnvs["p-1"]!.length).toBeGreaterThan(0);
    expect((await mockFetch("POST", `${O}/projects/p-1/delete`, { confirm: "storefront" })).status).toBe(204);
    expect(db.projects.some((p) => p.id === "p-1")).toBe(false);
    expect(db.serviceEnvs["p-1"]).toBeUndefined();
    expect(db.deployments["se-1"]).toBeUndefined();
    expect(db.repos.find((r) => r.repo_id === 101)!.project_id).toBeNull();
    expect((await mockFetch("POST", `${O}/projects/p-1/delete`, { confirm: "storefront" })).status).toBe(404);
  });

  it("deleting a project drops it from any blob store connected to it", async () => {
    await mockFetch("POST", `${O}/stores/st-1/connections`, { project_id: "p-1", prefix: "ASSETS" });
    await mockFetch("POST", `${O}/projects/p-1/delete`, { confirm: "storefront" });
    expect(db.blob.stores[0]!.connections.map((c) => c.project_id)).toEqual(["p-2"]);
  });

  it("only admins delete a project, only owners a team", async () => {
    setMockRole("developer");
    expect((await mockFetch("POST", `${O}/projects/p-1/delete`, { confirm: "storefront" })).status).toBe(403);
    setMockRole("admin");
    expect((await mockFetch("POST", `${O}/delete`, { confirm: "acme" })).status).toBe(403);
  });

  it("deleting a team asks for its slug and removes it from your teams", async () => {
    expect((await mockFetch("POST", `${O}/delete`, { confirm: "Acme" })).status).toBe(400);
    expect((await mockFetch("POST", `${O}/delete`, { confirm: "acme" })).status).toBe(204);
    expect(db.me.orgs).toEqual([]);
  });

  it("leaving a team takes it out of your list, but not as the last owner", async () => {
    expect((await mockFetch("DELETE", `${O}/members/u-1`)).status).toBe(409);
    await mockFetch("PATCH", `${O}/members/u-2`, { role: "owner" });
    expect((await mockFetch("DELETE", `${O}/members/u-1`)).status).toBe(204);
    expect(db.me.orgs).toEqual([]);
  });
});
