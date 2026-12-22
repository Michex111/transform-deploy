/** Usage over time, the team's security rules and tokens, and log drains. */
import type { LogDrain, TeamToken } from "../types";
import { db } from "./data";
import { audit, needs } from "./org";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";

route("GET", `${O}/usage/history`, ({ q }) => {
  const days = Math.min(90, Math.max(1, Number(q.get("days") ?? 30)));
  const items = db.projects.flatMap((p, pi) =>
    Array.from({ length: days }, (_, i) => {
      // The same numbers every time, so that pages and tests agree.
      const wave = 1 + Math.sin((i + pi * 3) / 4) / 2;
      const scale = pi === 0 ? 1 : 0.3;
      return {
        day: new Date(Date.now() - i * 86_400_000).toISOString().slice(0, 10), project_id: p.id,
        requests: Math.round(1200 * wave * scale), bytes_in: Math.round(400_000 * wave * scale), bytes_out: Math.round(9_000_000 * wave * scale),
        build_minutes: Math.round(30 * wave * scale) / 10, instance_hours: Math.round(48 * scale), memory_gb_hours: Math.round(24 * scale * wave * 10) / 10,
      };
    }),
  );
  return json({ items });
});

const security = () => ({
  require_verified_commits: db.security.verified,
  tokens_revoked_at: db.security.revokedAt,
  tokens: db.security.tokens.filter((t) => !db.security.revokedAt || t.created_at > db.security.revokedAt),
});
route("GET", `${O}/security`, () => needs("admin") ?? json(security()));
route("PATCH", `${O}/security`, ({ body }) => {
  const deny = needs("owner");
  if (deny) return deny;
  db.security.verified = !!(body as { require_verified_commits?: boolean }).require_verified_commits;
  audit("security.update", "org", "acme", { require_verified_commits: db.security.verified });
  return json(security());
});
route("POST", `${O}/security/revoke-tokens`, () => {
  const deny = needs("owner");
  if (deny) return deny;
  db.security.revokedAt = new Date().toISOString();
  return json(security());
});
route("DELETE", `${O}/security/tokens/{id}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const t = db.security.tokens.find((x: TeamToken) => x.id === p[1]);
  if (!t?.scoped) return problem(404, "Token not found");
  db.security.tokens = db.security.tokens.filter((x) => x.id !== t.id);
  return empty();
});

route("GET", `${O}/log-drains`, () => needs("admin") ?? json({ items: db.logDrains }));
route("POST", `${O}/log-drains`, ({ body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const { url = "", projects = [] } = (body ?? {}) as { url?: string; projects?: string[] };
  if (!/^https:\/\/[^/]+/.test(url) || /localhost|127\.0\.0\.1/.test(url)) return problem(422, "Bad URL", "Use an https URL on the public internet.");
  if (db.logDrains.length >= 5) return problem(409, "Limit reached", "an organization may have 5 log drains");
  const secret = `whsec_mock${Math.random().toString(36).slice(2, 12)}`;
  const drain: LogDrain = { id: `drain-${db.logDrains.length + 1}`, url, hint: secret.slice(-4), projects, created_at: new Date().toISOString(), last_sent_at: null, last_error: null };
  db.logDrains.push(drain);
  return json({ drain, secret }, 201);
});
route("DELETE", `${O}/log-drains/{id}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!db.logDrains.some((d) => d.id === p[1])) return problem(404, "Not found");
  db.logDrains = db.logDrains.filter((d) => d.id !== p[1]);
  return empty();
});
