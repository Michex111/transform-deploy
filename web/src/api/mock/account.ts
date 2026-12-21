/** The signed-in person: default team, personal tokens, invitations, linked logins, notification preferences, account deletion. */
import type { IdentityProvider, NotificationKind, Role } from "../types";
import { db } from "./data";
import { audit } from "./org";
import { empty, json, problem, route } from "./router";

const ALNUM = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
const rand = (n: number) => Array.from({ length: n }, () => ALNUM[Math.floor(Math.random() * ALNUM.length)]).join("");
const nowIso = () => new Date().toISOString();
const acct = () => db.account;
const PROVIDERS: IdentityProvider[] = ["github", "google", "email"];
export const NOTIFICATION_KINDS: NotificationKind[] = ["deploy_failed", "alert_fired", "usage_80", "invite"];

// -- the person ---------------------------------------------------------------------------------------------------------------
route("PATCH", "/api/v1/me", ({ body }) => {
  const { default_org } = (body ?? {}) as { default_org?: string | null };
  if (default_org && !db.me.orgs.some((o) => o.org.slug === default_org)) return problem(422, "Not your team", "Pick one of the teams you belong to.");
  db.me.default_org = default_org ?? null;
  return json(db.me);
});
route("DELETE", "/api/v1/me", ({ body }) => {
  const { confirm } = (body ?? {}) as { confirm?: string };
  if (confirm !== db.me.user.username) return problem(400, "Not confirmed", `Type your username, ${db.me.user.username}, to confirm.`);
  if (db.me.orgs.some((o) => o.role === "owner") && db.members.length > 1) return problem(409, "You own a team", "You are the only owner of a team that has other members. Hand it over or delete it first.");
  localStorage.removeItem("mock_session");
  return empty();
});

// -- personal access tokens -----------------------------------------------------------------------------------------------------
const tokenView = ({ value, ...t }: (typeof db.account.tokens)[number]) => (void value, t);
route("GET", "/api/v1/me/tokens", () => json({ items: acct().tokens.map(tokenView) }));
route("POST", "/api/v1/me/tokens", ({ body }) => {
  const b = (body ?? {}) as { name?: string; scope?: string; expires_in_days?: number | null };
  const name = (b.name ?? "").trim();
  if (!name || name.length > 64) return problem(422, "Bad name", "Give the token a name of up to 64 characters.");
  const scope = b.scope ?? "full";
  if (scope !== "full" && !db.me.orgs.some((o) => o.org.slug === scope)) return problem(422, "Bad scope", "A token covers every team you belong to (full) or one of them.");
  const days = b.expires_in_days ?? null;
  if (days !== null && (!Number.isInteger(days) || days < 1 || days > 365)) return problem(422, "Bad expiry", "A token lasts 1 to 365 days, or does not expire.");
  const value = `trf_pat_${rand(32)}`;
  const t = { id: `pt-${acct().next++}`, name, scope, hint: value.slice(-4), created_at: nowIso(), last_used_at: null, expires_at: days ? new Date(Date.now() + days * 86_400_000).toISOString() : null, value };
  acct().tokens.push(t);
  return json({ token: tokenView(t), value }, 201);
});
route("DELETE", "/api/v1/me/tokens/{id}", ({ p }) => {
  if (!acct().tokens.some((t) => t.id === p[0])) return problem(404, "Token not found");
  acct().tokens = acct().tokens.filter((t) => t.id !== p[0]);
  return empty();
});

// -- invitations -----------------------------------------------------------------------------------------------------------------
route("GET", "/api/v1/me/invites", () => json({ items: acct().invites }));
route("POST", "/api/v1/invites/{id}/accept", ({ p }) => {
  const iv = acct().invites.find((x) => x.id === p[0]);
  if (!iv) return problem(404, "Invitation not found", "It may have been withdrawn.");
  db.me.orgs.push({ org: { id: `org-${iv.org.slug}`, slug: iv.org.slug, name: iv.org.name, created_at: nowIso() }, role: iv.role as Role });
  acct().invites = acct().invites.filter((x) => x !== iv);
  audit("member.join", "user", db.me.user.id, { team: iv.org.slug });
  return json(db.me);
});
route("POST", "/api/v1/invites/{id}/decline", ({ p }) => {
  if (!acct().invites.some((x) => x.id === p[0])) return problem(404, "Invitation not found", "It may have been withdrawn.");
  acct().invites = acct().invites.filter((x) => x.id !== p[0]);
  return empty();
});

// -- linked logins ---------------------------------------------------------------------------------------------------------------
const identities = () => ({ items: acct().identities, available: PROVIDERS.filter((p) => !acct().identities.some((i) => i.provider === p)) });
route("GET", "/api/v1/me/identities", () => json(identities()));
route("POST", "/api/v1/me/identities/{provider}", ({ p }) => {
  const provider = p[0] as IdentityProvider;
  if (!PROVIDERS.includes(provider)) return problem(404, "Unknown provider");
  if (acct().identities.some((i) => i.provider === provider)) return problem(409, "Already linked", `${provider} is already linked to your account.`);
  // The real server sends the browser to the provider; the mock links it at once.
  acct().identities.push({ provider, label: provider === "google" ? "ada@gmail.example" : (db.me.user.email ?? ""), linked_at: nowIso() });
  return json({ url: null });
});
route("DELETE", "/api/v1/me/identities/{provider}", ({ p }) => {
  const i = acct().identities.find((x) => x.provider === p[0]);
  if (!i) return problem(404, "Not linked");
  if (acct().identities.length === 1) return problem(409, "Last sign-in method", "This is the only way you can sign in. Link another one first.");
  acct().identities = acct().identities.filter((x) => x !== i);
  return empty();
});

// -- notification preferences --------------------------------------------------------------------------------------------------------
route("GET", "/api/v1/me/notification-prefs", () => json({ prefs: acct().prefs }));
route("PUT", "/api/v1/me/notification-prefs", ({ body }) => {
  const prefs = (body as { prefs?: Record<string, { in_app?: unknown; email?: unknown }> } | undefined)?.prefs;
  if (!prefs || NOTIFICATION_KINDS.some((k) => typeof prefs[k]?.in_app !== "boolean" || typeof prefs[k]?.email !== "boolean")) return problem(422, "Bad preferences", "Send in_app and email, true or false, for every kind.");
  acct().prefs = Object.fromEntries(NOTIFICATION_KINDS.map((k) => [k, { in_app: prefs[k]!.in_app as boolean, email: prefs[k]!.email as boolean }])) as typeof acct.prototype extends never ? never : (typeof db.account)["prefs"];
  return json({ prefs: acct().prefs });
});
