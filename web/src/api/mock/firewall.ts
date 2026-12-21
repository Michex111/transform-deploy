/**
 * The firewall of each service environment, over the fake edge traffic: a live configuration, a draft that changes are staged
 * in until published, an audit log, persistent actions, and traffic/bot summaries computed by applying the live rules to the
 * requests of ./edge.ts (the real routers would record the decision per request).
 */
import { matchGroups } from "@/lib/conditions";
import { FW_ACTIONS_SERIES, diffConfig, hostError, hostMatches, ipError, ipIn, isRateLimit, ruleError, type FwAuditEntry, type FwBots, type FwConfig, type FwDecision, type FwState, type FwStore, type FwTraffic, type IpEntry } from "@/lib/firewall";
import { db } from "./data";
import { edgeSamples, type EdgeSample } from "./edge";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}/service-envs/{id}/firewall";
const MIN = 60_000;
const clone = <T,>(x: T): T => JSON.parse(JSON.stringify(x)) as T;
const known = (id: string) => Object.values(db.serviceEnvs).flat().some((e) => e.id === id);
const ago = (min: number) => new Date(Date.now() - min * MIN).toISOString();

function seed(): FwStore {
  const live: FwConfig = {
    rules: [{ id: "r-1", name: "Block scrapers", description: "Scrapers that identify themselves", conditions: [[{ id: "c1", attr: "ua", op: "contains", value: "scraper" }]], action: { action: "deny", params: {} }, enabled: true }],
    ip_blocks: [{ id: "ip-1", ip: "203.0.113.7", host: "*", note: "Abusive scanner" }],
    bypasses: [],
    bots: { protection: "log", ai: "allow" },
    known_bad_bots: "log",
  };
  return {
    live,
    draft: clone(live),
    draft_at: new Date().toISOString(),
    attack: { enabled: false, until: null },
    audit: [
      { id: "a-1", at: ago(60 * 26), actor: "Ada Lovelace", kind: "ip_block", text: "You created IP Blocking Rule for host * on IP 203.0.113.7" },
      { id: "a-2", at: ago(60 * 26), actor: "Ada Lovelace", kind: "publish", text: "Ada Lovelace published 1 change" },
    ],
    persistent: [
      { id: "pa-1", type: "rate_limit", action: "deny", host: "api.acme.example", ip: "54.183.149.10", start: ago(40), end: new Date(Date.now() + 20 * MIN).toISOString(), requests: 312 },
      { id: "pa-2", type: "rule", action: "challenge", host: "api.acme.example", ip: "18.46.211.77", start: ago(180), end: ago(120), requests: 41 },
      { id: "pa-3", type: "rate_limit", action: "deny", host: "storefront.acme.example", ip: "82.99.30.4", start: ago(300), end: ago(240), requests: 88 },
    ],
  };
}
const store = (id: string): FwStore => (db.firewall[id] ??= seed());

function stateOf(id: string): FwState {
  const s = store(id);
  return { live: s.live, draft: s.draft, changes: diffConfig(s.live, s.draft).map((c) => ({ ...c, at: s.draft_at })), attack: attackNow(s) };
}
const attackNow = (s: FwStore) => (s.attack.enabled && s.attack.until && Date.parse(s.attack.until) < Date.now() ? { enabled: false, until: null } : s.attack);
const actor = () => db.me.user.display_name ?? db.me.user.username;
const log = (s: FwStore, kind: FwAuditEntry["kind"], text: string) => s.audit.unshift({ id: `a-${Date.now()}-${s.audit.length}`, at: new Date().toISOString(), actor: actor(), kind, text });

route("GET", `${O}/config`, ({ p }) => (known(p[1]!) ? json(stateOf(p[1]!)) : problem(404, "Service environment not found")));

/** Replace the draft. Plan limits and rule validity are checked here, so a draft is always publishable. */
route("PUT", `${O}/config`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const c = (body as { config?: FwConfig } | undefined)?.config;
  if (!c || !Array.isArray(c.rules) || !Array.isArray(c.ip_blocks) || !Array.isArray(c.bypasses) || !c.bots) return problem(400, "Bad configuration");
  for (const r of c.rules) {
    const e = ruleError(r);
    if (e) return problem(400, "Bad rule", `${r.name || "A rule"}: ${e}`);
  }
  for (const e of [...c.ip_blocks, ...c.bypasses]) {
    const bad = ipError(e.ip) ?? hostError(e.host);
    if (bad) return problem(400, "Bad address", `${e.ip || "An entry"}: ${bad}`);
  }
  const lim = limitsNow().firewall;
  if (c.rules.filter((r) => !isRateLimit(r)).length > lim.rules) return problem(409, "Limit reached", `Your plan allows ${lim.rules} rules.`);
  if (c.rules.filter(isRateLimit).length > lim.rate_limits) return problem(409, "Limit reached", `Your plan allows ${lim.rate_limits} rate limits.`);
  if (c.ip_blocks.length > lim.ip_blocks) return problem(409, "Limit reached", `Your plan allows ${lim.ip_blocks} IP blocks.`);
  if (c.bypasses.length > lim.bypasses) return problem(409, "Limit reached", lim.bypasses === 0 ? "System bypass rules are part of Pro." : `Your plan allows ${lim.bypasses} system bypass rules.`);
  const s = store(p[1]!);
  s.draft = { rules: c.rules, ip_blocks: c.ip_blocks, bypasses: c.bypasses, bots: c.bots, known_bad_bots: c.known_bad_bots ?? "off" };
  s.draft_at = new Date().toISOString();
  return json(stateOf(p[1]!));
});

route("POST", `${O}/publish`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const s = store(p[1]!);
  const changes = diffConfig(s.live, s.draft);
  if (!changes.length) return problem(409, "Nothing to publish");
  for (const c of changes) log(s, c.id.startsWith("rule") ? "rule" : c.id.startsWith("ip") ? "ip_block" : c.id.startsWith("bypass") ? "bypass" : "bots", c.text);
  log(s, "publish", `${actor()} published ${changes.length} change${changes.length === 1 ? "" : "s"}`);
  s.live = clone(s.draft);
  audit("firewall.publish", "service_env", p[1]!, { changes: changes.length });
  return json(stateOf(p[1]!));
});

route("POST", `${O}/discard`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const s = store(p[1]!);
  s.draft = clone(s.live);
  return json(stateOf(p[1]!));
});

/** Attack Mode applies at once (it is not staged): every visitor is challenged until it ends. `hours: 0` means until turned off. */
route("PUT", `${O}/attack-mode`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const b = body as { enabled?: boolean; hours?: number } | undefined;
  if (typeof b?.enabled !== "boolean") return problem(400, "enabled needed");
  if (b.enabled && ![0, 1, 6, 24].includes(Number(b.hours ?? 0))) return problem(400, "Bad duration", "hours must be 1, 6, 24 or 0 (until turned off).");
  const s = store(p[1]!);
  s.attack = b.enabled ? { enabled: true, until: b.hours ? new Date(Date.now() + b.hours * 3600_000).toISOString() : null } : { enabled: false, until: null };
  log(s, "attack_mode", b.enabled ? `${actor()} turned Attack Mode on${b.hours ? ` for ${b.hours} hour${b.hours === 1 ? "" : "s"}` : ""}` : `${actor()} turned Attack Mode off`);
  audit("firewall.attack_mode", "service_env", p[1]!, { enabled: b.enabled });
  return json(stateOf(p[1]!));
});

// -- decisions over the traffic --------------------------------------------------------------------------------------------
const BAD_UAS = ["ai_scraper", "HeadlessChrome"];
const sampleValue = (s: EdgeSample, attr: string): string => {
  switch (attr) {
    case "path": case "raw_path": return s.path;
    case "method": return s.method;
    case "ua": return s.ua;
    case "host": return s.host;
    case "env": return "production";
    case "ip": return s.ip;
    case "protocol": return "HTTP/2";
    case "scheme": return "https";
    case "country": return s.country;
    case "bot_name": return s.bot?.name ?? "";
    case "bot_category": return s.bot?.category ?? "";
    default: return "";
  }
};
const unit = (s: EdgeSample, salt: string) => (Math.abs([...`${s.t}${s.ip}${salt}`].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7)) % 1000) / 1000;
const listed = (es: IpEntry[], s: EdgeSample) => es.find((e) => ipIn(e.ip, s.ip) && hostMatches(e.host, s.host));

/** What the live firewall did with one request, and which rule did it. Follows the Execution Order. */
export function decide(cfg: FwConfig, attack: boolean, s: EdgeSample): { action: FwDecision; rule: string } {
  if (listed(cfg.bypasses, s)) return { action: "allowed", rule: "System Bypass" };
  if (attack && !s.bot?.verified) return { action: "challenged", rule: "Attack Challenge Mode" };
  if (listed(cfg.ip_blocks, s)) return { action: "denied", rule: "IP Blocking" };
  let logged: string | undefined;
  for (const r of cfg.rules) {
    if (!r.enabled || !matchGroups(r.conditions, (a) => sampleValue(s, a))) continue;
    const a = r.action;
    if (a.action === "log") logged ??= r.name;
    else if (a.action === "bypass") return { action: "allowed", rule: r.name };
    else if (a.action === "deny") return { action: "denied", rule: r.name };
    else if (a.action === "challenge") return { action: "challenged", rule: r.name };
    else if (a.action === "redirect") return { action: "allowed", rule: r.name };
    else if (a.action === "ratelimit" && unit(s, r.id) < 0.15) return { action: a.params.then === "log" ? "logged" : "rate_limited", rule: r.name };
  }
  if (s.bot) {
    if (s.bot.category === "ai_crawler" && cfg.bots.ai !== "allow") return { action: cfg.bots.ai === "deny" ? "denied" : "logged", rule: "AI Bots" };
    if (!s.bot.verified && cfg.bots.protection !== "off") return { action: cfg.bots.protection === "challenge" ? "challenged" : "logged", rule: "Bot Protection" };
  }
  if (cfg.known_bad_bots !== "off" && BAD_UAS.some((u) => s.ua.includes(u))) return { action: cfg.known_bad_bots === "deny" ? "denied" : "logged", rule: "Known Bad Bots" };
  return logged ? { action: "logged", rule: logged } : { action: "allowed", rule: "" };
}

function window(q: URLSearchParams) {
  const to = q.get("to") ? Number(q.get("to")) * 1000 : Date.now();
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 60 * MIN;
  return to > from ? { from, to } : undefined;
}
const DIMS: Record<string, (s: EdgeSample, rule: string) => string> = { ip: (s) => s.ip, ua: (s) => s.ua, path: (s) => s.path, host: (s) => s.host, as_name: (s) => s.as_name, country: (s) => s.country, rule: (_s, r) => r };

/** GET …/firewall/traffic?from&to&group=ip|ua|path|host|as_name|country|rule&action=denied,challenged. */
route("GET", `${O}/traffic`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const w = window(q);
  if (!w) return problem(400, "Bad range", "to must be after from");
  const group = q.get("group") ?? "ip";
  if (!DIMS[group]) return problem(400, "Unknown group", `group must be one of ${Object.keys(DIMS).join(", ")}`);
  const only = (q.get("action") ?? "").split(",").filter(Boolean);
  const filters = (q.get("filter") ?? "").split(",").filter(Boolean).flatMap((f) => {
    const i = f.indexOf(":");
    const dim = f.slice(0, i);
    return i > 0 && DIMS[dim] ? [{ dim, value: decodeURIComponent(f.slice(i + 1)) }] : [];
  });
  const s = store(p[1]!);
  const att = attackNow(s).enabled;
  const samples = edgeSamples(p[1]!, w.from, w.to);
  const step = Math.max(MIN, Math.ceil((w.to - w.from) / 48 / MIN) * MIN);
  const n = Math.ceil((w.to - w.from) / step);
  const zero = () => Object.fromEntries(FW_ACTIONS_SERIES.map((x) => [x.key, 0])) as Record<FwDecision, number>;
  const series = Array.from({ length: n }, (_, i) => ({ t: Math.floor((w.from + i * step) / 1000), ...zero() }));
  const totals = zero();
  const groups = new Map<string, { count: number; series: number[] }>();
  for (const x of samples) {
    const d = decide(s.live, att, x);
    if (!filters.every((f) => DIMS[f.dim]!(x, d.rule) === f.value)) continue;
    series[Math.min(n - 1, Math.floor((x.t - w.from) / step))]![d.action] += x.w;
    totals[d.action] += x.w;
    if (only.length && !only.includes(d.action)) continue;
    const key = DIMS[group]!(x, d.rule);
    if (group === "rule" && !key) continue;
    const g = groups.get(key) ?? { count: 0, series: new Array(12).fill(0) as number[] };
    g.count += x.w;
    g.series[Math.min(11, Math.floor(((x.t - w.from) / (w.to - w.from)) * 12))]! += x.w;
    groups.set(key, g);
  }
  const out: FwTraffic = { from: Math.floor(w.from / 1000), to: Math.floor(w.to / 1000), step: step / 1000, series, totals, group, groups: [...groups.entries()].map(([key, g]) => ({ key, ...g })).sort((a, b) => b.count - a.count).slice(0, 50) };
  return json(out);
});

/** GET …/firewall/bots?from&to: how much of the traffic is bots, and which. */
route("GET", `${O}/bots`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const w = window(q);
  if (!w) return problem(400, "Bad range", "to must be after from");
  const samples = edgeSamples(p[1]!, w.from, w.to);
  const step = Math.max(MIN, Math.ceil((w.to - w.from) / 48 / MIN) * MIN);
  const n = Math.ceil((w.to - w.from) / step);
  const series = Array.from({ length: n }, (_, i) => ({ t: Math.floor((w.from + i * step) / 1000), requests: 0, bots: 0 }));
  const by = new Map<string, { name: string; category: string; verified: boolean; count: number; series: number[] }>();
  let total = 0;
  let bots = 0;
  for (const x of samples) {
    const b = series[Math.min(n - 1, Math.floor((x.t - w.from) / step))]!;
    b.requests += x.w;
    total += x.w;
    if (!x.bot) continue;
    b.bots += x.w;
    bots += x.w;
    const g = by.get(x.bot.name) ?? { name: x.bot.name, category: x.bot.category, verified: x.bot.verified, count: 0, series: new Array(12).fill(0) as number[] };
    g.count += x.w;
    g.series[Math.min(11, Math.floor(((x.t - w.from) / (w.to - w.from)) * 12))]! += x.w;
    by.set(x.bot.name, g);
  }
  const list = (v: boolean) => [...by.values()].filter((g) => g.verified === v).sort((a, b) => b.count - a.count).map(({ verified: _v, ...g }) => g);
  const out: FwBots = { total, bot_requests: bots, series, verified: list(true), unknown: list(false) };
  return json(out);
});

route("GET", `${O}/audit`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const w = window(q);
  if (!w) return problem(400, "Bad range", "to must be after from");
  const kind = q.get("kind");
  return json({ items: store(p[1]!).audit.filter((e) => Date.parse(e.at) >= w.from && Date.parse(e.at) <= w.to && (!kind || e.kind === kind)) });
});

route("GET", `${O}/persistent-actions`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const w = window(q);
  if (!w) return problem(400, "Bad range", "to must be after from");
  const type = q.get("type");
  const action = q.get("action");
  const text = (q.get("q") ?? "").toLowerCase();
  const items = store(p[1]!).persistent.filter((a) => Date.parse(a.end) >= w.from && Date.parse(a.start) <= w.to && (!type || a.type === type) && (!action || a.action === action) && (!text || a.ip.includes(text) || a.host.toLowerCase().includes(text)));
  return json({ items });
});
route("DELETE", `${O}/persistent-actions/{pid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const s = store(p[1]!);
  if (!s.persistent.some((a) => a.id === p[2])) return problem(404, "Persistent action not found");
  s.persistent = s.persistent.filter((a) => a.id !== p[2]);
  return empty();
});

