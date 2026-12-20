/**
 * The CDN of each service environment: a summary computed from the fake edge traffic, cache purges, redirects, and routing rules
 * with their history. Redirects and rules apply at once (no staging), and each change is logged.
 */
import { redirectError, routeError, splitList, purgeError, type CdnShare, type CdnSummary, type Purge, type Redirect, type RoutingRule, type CdnStore, type PurgeKind, type PurgeLayer } from "@/lib/cdn";
import { db } from "./data";
import { edgeSamples } from "./edge";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}/service-envs/{id}/cdn";
const MIN = 60_000;
const known = (id: string) => Object.values(db.serviceEnvs).flat().some((e) => e.id === id);
const ago = (min: number) => new Date(Date.now() - min * MIN).toISOString();
const actor = () => db.me.user.display_name ?? db.me.user.username;
const uid = (p: string) => `${p}-${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}`;

function seed(): CdnStore {
  return {
    redirects: [{ id: "rd-1", source: "/old-pricing", destination: "/pricing", status: 308, case_sensitive: false }],
    routes: [
      { id: "rt-1", name: "Legacy blog", description: "The blog moved under /articles", enabled: true, conditions: [[{ id: "c1", attr: "path", op: "starts", value: "/blog/" }]], case_sensitive: false, actions: [{ action: "redirect", params: { to: "/articles", status: "302" } }] },
      { id: "rt-2", name: "Security headers", description: "", enabled: true, conditions: [[{ id: "c2", attr: "path", op: "starts", value: "/" }]], case_sensitive: false, actions: [{ action: "response_header", params: { name: "X-Frame-Options", value: "DENY" } }] },
    ],
    history: [
      { id: "h-1", at: ago(60 * 30), actor: "Ada Lovelace", text: "You created rule “Legacy blog”" },
      { id: "h-2", at: ago(60 * 30), actor: "Ada Lovelace", text: "You created rule “Security headers”" },
    ],
    purges: [{ id: "pg-1", at: ago(60 * 5), actor: "Ada Lovelace", kind: "tag", targets: ["catalog"], layer: "edge" }],
  };
}
const store = (id: string): CdnStore => (db.cdn[id] ??= seed());
const log = (s: CdnStore, text: string) => s.history.unshift({ id: uid("h"), at: new Date().toISOString(), actor: actor(), text });

// -- summary ----------------------------------------------------------------------------------------------------------------------
const p90 = (xs: number[]) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.min(xs.length - 1, Math.ceil(xs.length * 0.9) - 1)]! : 0);
const shares = (m: Map<string, number>): CdnShare[] => {
  const total = [...m.values()].reduce((a, b) => a + b, 0) || 1;
  return [...m.entries()].map(([name, requests]) => ({ name, requests, share: requests / total })).sort((a, b) => b.requests - a.requests);
};

route("GET", `${O}/summary`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const now = Date.now();
  const to = q.get("to") ? Number(q.get("to")) * 1000 : now;
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 60 * MIN;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const samples = edgeSamples(p[1]!, from, to, now);
  const N = 12;
  const at = (t: number) => Math.min(N - 1, Math.floor(((t - from) / (to - from)) * N));
  const zeros = () => new Array<number>(N).fill(0);
  const routers = new Map<string, number>();
  const hosts = new Map<string, number>();
  const req = zeros(), err = zeros(), hit = zeros(), miss = zeros(), byp = zeros(), st = zeros();
  const lat: number[][] = Array.from({ length: N }, () => []);
  const files = new Map<string, { requests: number; bytes: number }>();
  let total = 0, errors = 0, hits = 0, misses = 0, bypasses = 0, sReq = 0, sBytes = 0;
  for (const s of samples) {
    const i = at(s.t);
    total += s.w;
    req[i]! += s.w;
    routers.set(s.router, (routers.get(s.router) ?? 0) + s.w);
    hosts.set(s.host, (hosts.get(s.host) ?? 0) + s.w);
    lat[i]!.push(s.ms);
    if (s.status >= 500) { errors += s.w; err[i]! += s.w; }
    if (s.cache === "HIT") { hits += s.w; hit[i]! += s.w; } else if (s.cache === "MISS") { misses += s.w; miss[i]! += s.w; } else { bypasses += s.w; byp[i]! += s.w; }
    if (/\.[a-z0-9]{2,5}$/i.test(s.path)) {
      sReq += s.w;
      sBytes += s.bytes_out * s.w;
      st[i]! += s.w;
      const f = files.get(s.path) ?? { requests: 0, bytes: 0 };
      f.requests += s.w;
      f.bytes += s.bytes_out * s.w;
      files.set(s.path, f);
    }
  }
  const out: CdnSummary = {
    from: Math.floor(from / 1000),
    to: Math.floor(to / 1000),
    routers: shares(routers),
    hosts: shares(hosts),
    requests: { total, error_rate: total ? errors / total : 0, ttfb_p90: p90(samples.map((s) => s.ms)), series: req, errors: err, ttfb: lat.map(p90) },
    caching: { hit_rate: total ? hits / total : 0, hits, misses, bypasses, hit_series: hit, miss_series: miss, bypass_series: byp },
    static: { requests: sReq, bytes: sBytes, series: st, top: [...files.entries()].map(([path, f]) => ({ path, ...f })).sort((a, b) => b.bytes - a.bytes).slice(0, 5) },
  };
  return json(out);
});

// -- purges ---------------------------------------------------------------------------------------------------------------------------
route("GET", `${O}/purges`, ({ p }) => (known(p[1]!) ? json({ items: store(p[1]!).purges }) : problem(404, "Service environment not found")));
route("POST", `${O}/purge`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const b = (body ?? {}) as { kind?: PurgeKind; tags?: string[]; paths?: string[]; layer?: PurgeLayer };
  if (b.kind !== "tag" && b.kind !== "path" && b.kind !== "all") return problem(400, "Bad purge", "kind must be tag, path or all");
  const targets = b.kind === "tag" ? (b.tags ?? []) : b.kind === "path" ? (b.paths ?? []) : [];
  const bad = purgeError(b.kind, targets.join(","));
  if (bad) return problem(400, "Bad purge", bad);
  if (b.kind === "all" && b.layer !== "edge" && b.layer !== "origin") return problem(400, "Bad purge", "layer must be edge or origin");
  const purge: Purge = { id: uid("pg"), at: new Date().toISOString(), actor: actor(), kind: b.kind, targets: splitList(targets.join(",")), layer: b.kind === "all" ? b.layer! : "edge" };
  store(p[1]!).purges.unshift(purge);
  audit("cdn.purge", "service_env", p[1]!, { kind: purge.kind });
  return json(purge, 201);
});

// -- redirects ------------------------------------------------------------------------------------------------------------------------
const norm = (r: Pick<Redirect, "source" | "case_sensitive">) => (r.case_sensitive ? r.source : r.source.toLowerCase());
const redirectLimit = (n: number) => {
  const max = limitsNow().redirects;
  return n > max ? problem(409, "Limit reached", max === 0 ? "Redirects are part of Pro." : `Your plan allows ${max} redirects.`) : null;
};
const cleanRedirect = (b: Partial<Redirect>): Omit<Redirect, "id"> => ({ source: String(b.source ?? "").trim(), destination: String(b.destination ?? "").trim(), status: Number(b.status ?? 308) as Redirect["status"], case_sensitive: !!b.case_sensitive });

route("GET", `${O}/redirects`, ({ p }) => (known(p[1]!) ? json({ items: store(p[1]!).redirects, limit: limitsNow().redirects }) : problem(404, "Service environment not found")));
route("POST", `${O}/redirects/import`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const items = ((body as { items?: Partial<Redirect>[] } | undefined)?.items ?? []).map(cleanRedirect);
  if (items.length === 0) return problem(400, "Nothing to import");
  const s = store(p[1]!);
  for (const [i, r] of items.entries()) {
    const e = redirectError(r);
    if (e) return problem(400, "Bad redirect", `Redirect ${i + 1}: ${e}`);
  }
  const seen = new Set(s.redirects.map(norm));
  const fresh = items.filter((r) => !seen.has(norm(r)) && seen.add(norm(r)));
  const over = redirectLimit(s.redirects.length + fresh.length);
  if (over) return over;
  s.redirects.push(...fresh.map((r) => ({ ...r, id: uid("rd") })));
  audit("cdn.redirects.import", "service_env", p[1]!, { added: fresh.length });
  return json({ added: fresh.length, skipped: items.length - fresh.length }, 201);
});
route("POST", `${O}/redirects`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const r = cleanRedirect((body ?? {}) as Partial<Redirect>);
  const e = redirectError(r);
  if (e) return problem(400, "Bad redirect", e);
  const s = store(p[1]!);
  const over = redirectLimit(s.redirects.length + 1);
  if (over) return over;
  if (s.redirects.some((x) => norm(x) === norm(r))) return problem(409, "Already redirected", `${r.source} already has a redirect.`);
  const made = { ...r, id: uid("rd") };
  s.redirects.push(made);
  audit("cdn.redirect.create", "service_env", p[1]!, { source: r.source });
  return json(made, 201);
});
route("PUT", `${O}/redirects/{rid}`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = known(p[1]!) ? store(p[1]!) : undefined;
  const cur = s?.redirects.find((x) => x.id === p[2]);
  if (!s || !cur) return problem(404, "Redirect not found");
  const r = cleanRedirect((body ?? {}) as Partial<Redirect>);
  const e = redirectError(r);
  if (e) return problem(400, "Bad redirect", e);
  if (s.redirects.some((x) => x.id !== cur.id && norm(x) === norm(r))) return problem(409, "Already redirected", `${r.source} already has a redirect.`);
  Object.assign(cur, r);
  return json(cur);
});
route("DELETE", `${O}/redirects/{rid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = known(p[1]!) ? store(p[1]!) : undefined;
  if (!s || !s.redirects.some((x) => x.id === p[2])) return problem(404, "Redirect not found");
  s.redirects = s.redirects.filter((x) => x.id !== p[2]);
  return empty();
});

// -- routing rules --------------------------------------------------------------------------------------------------------------------
const cleanRoute = (b: Partial<RoutingRule>): Omit<RoutingRule, "id"> => ({ name: String(b.name ?? "").trim(), description: String(b.description ?? ""), enabled: b.enabled !== false, conditions: Array.isArray(b.conditions) ? b.conditions : [], case_sensitive: !!b.case_sensitive, actions: Array.isArray(b.actions) ? b.actions : [] });
const routeLimit = (n: number) => (n > limitsNow().routing_rules ? problem(409, "Limit reached", `Your plan allows ${limitsNow().routing_rules} routing rules.`) : null);

route("GET", `${O}/routes/history`, ({ p }) => (known(p[1]!) ? json({ items: store(p[1]!).history }) : problem(404, "Service environment not found")));
route("GET", `${O}/routes`, ({ p }) => (known(p[1]!) ? json({ items: store(p[1]!).routes, limit: limitsNow().routing_rules }) : problem(404, "Service environment not found")));
/** The order is the evaluation order, so this is the one call that changes it: it must list every rule exactly once. */
route("PUT", `${O}/routes/order`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const s = store(p[1]!);
  const ids = (body as { ids?: string[] } | undefined)?.ids;
  if (!Array.isArray(ids) || ids.length !== s.routes.length || new Set(ids).size !== ids.length || !ids.every((id) => s.routes.some((r) => r.id === id))) return problem(400, "Bad order", "List every routing rule exactly once.");
  s.routes = ids.map((id) => s.routes.find((r) => r.id === id)!);
  log(s, "You changed the order of the routing rules");
  return json({ items: s.routes });
});
route("POST", `${O}/routes`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const r = cleanRoute((body ?? {}) as Partial<RoutingRule>);
  const e = routeError(r);
  if (e) return problem(400, "Bad rule", e);
  const s = store(p[1]!);
  const over = routeLimit(s.routes.length + 1);
  if (over) return over;
  const made = { ...r, id: uid("rt") };
  s.routes.push(made);
  log(s, `You created rule “${made.name}”`);
  audit("cdn.route.create", "service_env", p[1]!, { name: made.name });
  return json(made, 201);
});
route("PUT", `${O}/routes/{rid}`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = known(p[1]!) ? store(p[1]!) : undefined;
  const cur = s?.routes.find((x) => x.id === p[2]);
  if (!s || !cur) return problem(404, "Routing rule not found");
  const r = cleanRoute((body ?? {}) as Partial<RoutingRule>);
  const e = routeError(r);
  if (e) return problem(400, "Bad rule", e);
  const edit = (x: Omit<RoutingRule, "id">) => JSON.stringify([x.name, x.description, x.conditions, x.case_sensitive, x.actions]);
  const edited = edit(r) !== edit(cur);
  const toggled = r.enabled !== cur.enabled;
  Object.assign(cur, r);
  if (edited) log(s, `You updated rule “${r.name}”`);
  if (toggled) log(s, `You ${r.enabled ? "enabled" : "disabled"} rule “${r.name}”`);
  return json(cur);
});
route("DELETE", `${O}/routes/{rid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = known(p[1]!) ? store(p[1]!) : undefined;
  const cur = s?.routes.find((x) => x.id === p[2]);
  if (!s || !cur) return problem(404, "Routing rule not found");
  s.routes = s.routes.filter((x) => x.id !== p[2]);
  log(s, `You deleted rule “${cur.name}”`);
  return empty();
});
