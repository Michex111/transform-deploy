/**
 * Fake edge traffic. The real routers see every request; this makes a believable, repeatable stream of them for a
 * service environment so that observability, firewall, analytics and CDN pages have something to aggregate.
 *
 * The same minute always yields the same requests (the generator is seeded by service environment and minute), so a chart
 * does not reshuffle when it refetches.
 */
import { db } from "./data";
import { json, problem, route } from "./router";

export interface EdgeSample {
  /** The service environment that served it. */
  service: string;
  /** Epoch milliseconds. */
  t: number;
  host: string;
  path: string;
  /** The path pattern that matched (`/v1/users/:id`). */
  route: string;
  method: string;
  status: number;
  ms: number;
  bytes_in: number;
  bytes_out: number;
  cache: "HIT" | "MISS" | "BYPASS";
  ip: string;
  country: string;
  asn: number;
  as_name: string;
  ua: string;
  bot?: { name: string; category: string; verified: boolean };
  referrer?: string;
  router: string;
  /** How many real requests this sample stands for (long ranges are thinned). */
  w: number;
}

const mulberry = (a: number) => () => {
  a |= 0;
  a = (a + 0x6d2b79f5) | 0;
  let t = Math.imul(a ^ (a >>> 15), 1 | a);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const hash = (s: string) => [...s].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7);
const pick = <T,>(r: () => number, xs: readonly T[], weights?: readonly number[]): T => {
  if (!weights) return xs[Math.floor(r() * xs.length)]!;
  let x = r() * weights.reduce((a, b) => a + b, 0);
  for (let i = 0; i < xs.length; i++) if ((x -= weights[i]!) < 0) return xs[i]!;
  return xs[xs.length - 1]!;
};

interface Profile {
  host: string;
  routes: { route: string; sample: string[]; method?: string; weight: number; ms: number; cacheable: boolean }[];
  /** Requests a minute at the quietest and busiest hours. */
  rate: [number, number];
}
const PROFILES: Record<string, Profile> = {
  "se-2": {
    host: "storefront.acme.example",
    rate: [2, 7],
    routes: [
      { route: "/", sample: ["/"], weight: 30, ms: 18, cacheable: true },
      { route: "/pricing", sample: ["/pricing"], weight: 14, ms: 16, cacheable: true },
      { route: "/blog/:slug", sample: ["/blog/launch", "/blog/roadmap", "/blog/edge-cache"], weight: 12, ms: 22, cacheable: true },
      { route: "/docs/:page", sample: ["/docs/start", "/docs/domains"], weight: 10, ms: 20, cacheable: true },
      { route: "/assets/:file", sample: ["/assets/app.4f1c.js", "/assets/app.9b2e.css", "/assets/logo.svg"], weight: 28, ms: 9, cacheable: true },
      { route: "/missing", sample: ["/old-page", "/wp-login.php"], weight: 6, ms: 12, cacheable: false },
    ],
  },
  "se-1": {
    host: "api.acme.example",
    rate: [3, 12],
    routes: [
      { route: "/v1/orders", sample: ["/v1/orders"], weight: 26, ms: 64, cacheable: false },
      { route: "/v1/orders/:id", sample: ["/v1/orders/8812", "/v1/orders/9034"], method: "GET", weight: 22, ms: 41, cacheable: false },
      { route: "/v1/users/:id", sample: ["/v1/users/17", "/v1/users/203"], weight: 18, ms: 33, cacheable: false },
      { route: "/v1/catalog", sample: ["/v1/catalog"], method: "GET", weight: 20, ms: 28, cacheable: true },
      { route: "/healthz", sample: ["/healthz"], method: "GET", weight: 10, ms: 4, cacheable: false },
      { route: "/v1/auth/login", sample: ["/v1/auth/login"], method: "POST", weight: 4, ms: 120, cacheable: false },
    ],
  },
};
const GENERIC: Profile = { host: "svc.acme.example", rate: [1, 4], routes: [{ route: "/", sample: ["/"], weight: 1, ms: 25, cacheable: true }] };

// A small pool of clients, a few much busier than the rest, so "top IPs" has something to rank.
const IPS = Array.from({ length: 24 }, (_, i) => `${[54, 18, 34, 82, 151, 91][i % 6]}.${(i * 37 + 11) % 255}.${(i * 91 + 5) % 255}.${1 + ((i * 53) % 250)}`);
const IP_W = IPS.map((_, i) => 100 / (i + 1));
const COUNTRIES = ["US", "DE", "GB", "IN", "FR", "BR", "JP", "CA"] as const;
const COUNTRY_W = [40, 18, 13, 12, 8, 4, 3, 2];
const ASNS = [
  [16509, "Amazon.com, Inc."],
  [15169, "Google LLC"],
  [8075, "Microsoft Corporation"],
  [7922, "Comcast Cable"],
  [3320, "Deutsche Telekom AG"],
] as const;
const UAS = ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/126.0", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) Safari/605.1", "Mozilla/5.0 (X11; Linux x86_64) Firefox/127.0", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5) Mobile Safari/604.1", "curl/8.7.1"];
const UA_W = [34, 30, 10, 20, 6];
const BOTS = [
  { name: "Googlebot", category: "search_engine", verified: true, ua: "Mozilla/5.0 (compatible; Googlebot/2.1)" },
  { name: "ai_scraper", category: "ai_crawler", verified: false, ua: "ai_scraper/1.4" },
  { name: "headless_chrome", category: "automation", verified: false, ua: "HeadlessChrome/126.0" },
] as const;
const REFERRERS = ["https://www.google.com/", "https://news.ycombinator.com/", "https://github.com/", "https://twitter.com/", undefined, undefined, undefined];

const MIN = 60_000;
/** A diurnal curve: quiet at night, busiest mid-afternoon UTC. */
const load = (t: number) => (Math.sin(((t % 86_400_000) / 86_400_000) * 2 * Math.PI - 2) + 1) / 2;

/** The requests a service environment served between two instants. Past 48 hours the stream is thinned and each sample is weighted. */
export function edgeSamples(seId: string, from: number, to: number, now = Date.now()): EdgeSample[] {
  const prof = PROFILES[seId] ?? GENERIC;
  const step = to - from > 48 * 60 * MIN ? 60 * MIN : MIN;
  const w = step / MIN;
  const out: EdgeSample[] = [];
  const first = Math.ceil(from / step) * step;
  for (let b = first; b < Math.min(to, now); b += step) {
    const r = mulberry(hash(seId) ^ Math.floor(b / step));
    const [lo, hi] = prof.rate;
    const n = step === MIN ? Math.round(lo + (hi - lo) * load(b) + (r() - 0.5) * 2) : Math.round(lo + (hi - lo) * load(b)) + 1;
    for (let i = 0; i < Math.max(0, step === MIN ? n : Math.min(n, 6)); i++) {
      const rt = pick(r, prof.routes, prof.routes.map((x) => x.weight));
      const bot = r() < 0.07 ? pick(r, BOTS) : undefined;
      const status = !rt.cacheable && rt.route === "/missing" ? 404 : r() < 0.012 ? 500 : r() < 0.03 ? pick(r, [400, 401, 404, 429]) : r() < 0.04 ? 304 : 200;
      const cache = rt.cacheable ? pick(r, ["HIT", "MISS", "BYPASS"] as const, [78, 18, 4]) : "BYPASS";
      const [asn, as_name] = bot ? ASNS[0] : pick(r, ASNS);
      out.push({
        service: seId,
        t: b + Math.floor(r() * step),
        host: prof.host,
        path: pick(r, rt.sample),
        route: rt.route,
        method: rt.method ?? pick(r, ["GET", "GET", "GET", "POST", "HEAD"] as const),
        status,
        ms: Math.max(1, Math.round(rt.ms * (0.6 + r() * 1.1) * (status >= 500 ? 3 : 1))),
        bytes_in: 300 + Math.floor(r() * 900),
        bytes_out: Math.floor((rt.cacheable ? 18_000 : 2_400) * (0.3 + r() * 1.4)),
        cache,
        ip: bot ? (bot.name === "Googlebot" ? "66.249.66.1" : bot.name === "ai_scraper" ? "203.0.113.7" : "198.51.100.23") : pick(r, IPS, IP_W),
        country: pick(r, COUNTRIES, COUNTRY_W),
        asn,
        as_name,
        ua: bot ? bot.ua : pick(r, UAS, UA_W),
        bot: bot ? { name: bot.name, category: bot.category, verified: bot.verified } : undefined,
        referrer: pick(r, REFERRERS),
        router: pick(r, ["edge-1", "edge-2"] as const, [70, 30]),
        w,
      });
    }
  }
  return out.sort((a, b) => a.t - b.t);
}

export const GROUPS = ["route", "path", "host", "method", "status", "ip", "country", "as_name", "ua", "bot", "referrer", "router", "cache", "service"] as const;
export type EdgeGroup = (typeof GROUPS)[number];
export const envLabel = (seId: string) => {
  const e = Object.values(db.serviceEnvs).flat().find((x) => x.id === seId);
  return e ? `${e.service_name} · ${e.environment_name}` : seId;
};
/** The value of a dimension for a sample, as text (what grouping and filtering compare). */
export const dimValue = (s: EdgeSample, g: EdgeGroup): string => (g === "bot" ? (s.bot?.name ?? "") : g === "status" ? String(s.status) : g === "referrer" ? (s.referrer ?? "Direct") : g === "service" ? envLabel(s.service) : String(s[g]));
const p75 = (xs: number[]) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.min(xs.length - 1, Math.ceil(xs.length * 0.75) - 1)]! : 0);

/** The request series over a range and the biggest values of one dimension. Used by the per-service and the org endpoints. */
export function summarize(samples: EdgeSample[], from: number, to: number, group: EdgeGroup, limit: number) {
  const buckets = 48;
  const step = Math.max(60_000, Math.ceil((to - from) / buckets / 60_000) * 60_000);
  const series = Array.from({ length: Math.ceil((to - from) / step) }, (_, i) => ({ t: Math.floor((from + i * step) / 1000), requests: 0, s2xx: 0, s3xx: 0, s4xx: 0, s5xx: 0, hit: 0, miss: 0, bypass: 0, bytes_out: 0, bytes_in: 0 }));
  const groups = new Map<string, { ref: string; requests: number; errors: number; cached: number; miss: number; bypass: number; bytes_out: number; bytes_in: number; ms: number[]; series: number[] }>();
  let total = 0;
  for (const s of samples) {
    const b = series[Math.min(series.length - 1, Math.floor((s.t - from) / step))]!;
    b.requests += s.w;
    b[`s${Math.floor(s.status / 100)}xx` as "s2xx"] += s.w;
    b[s.cache === "HIT" ? "hit" : s.cache === "MISS" ? "miss" : "bypass"] += s.w;
    b.bytes_out += s.bytes_out * s.w;
    b.bytes_in += s.bytes_in * s.w;
    total += s.w;
    const k = dimValue(s, group);
    const g = groups.get(k) ?? { ref: group === "service" ? s.service : "", requests: 0, errors: 0, cached: 0, miss: 0, bypass: 0, bytes_out: 0, bytes_in: 0, ms: [], series: new Array(12).fill(0) as number[] };
    g.requests += s.w;
    if (s.status >= 500) g.errors += s.w;
    if (s.cache === "HIT") g.cached += s.w;
    else if (s.cache === "MISS") g.miss += s.w;
    else g.bypass += s.w;
    g.bytes_out += s.bytes_out * s.w;
    g.bytes_in += s.bytes_in * s.w;
    g.ms.push(s.ms);
    g.series[Math.min(11, Math.floor(((s.t - from) / (to - from)) * 12))]! += s.w;
    groups.set(k, g);
  }
  return {
    from: Math.floor(from / 1000),
    to: Math.floor(to / 1000),
    step: step / 1000,
    total,
    series,
    group,
    groups: [...groups.entries()].map(([key, g]) => ({ key, ref: g.ref || undefined, requests: g.requests, errors: g.errors, cached: g.cached, miss: g.miss, bypass: g.bypass, bytes_out: g.bytes_out, bytes_in: g.bytes_in, p75_ms: p75(g.ms), series: g.series })).sort((a, b) => b.requests - a.requests).slice(0, limit),
  };
}

const O = "/api/v1/orgs/{org}/service-envs/{id}";
const known = (id: string) => Object.values(db.serviceEnvs).flat().some((e) => e.id === id);

/** Reads `from`, `to` (epoch seconds), `group` and `limit` the way both summary endpoints take them. */
export function summaryArgs(q: URLSearchParams, now = Date.now()): { from: number; to: number; group: EdgeGroup; limit: number } | Response {
  const to = q.get("to") ? Number(q.get("to")) * 1000 : now;
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 60 * MIN;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const group = (q.get("group") ?? "route") as EdgeGroup;
  if (!GROUPS.includes(group)) return problem(400, "Unknown group", `group must be one of ${GROUPS.join(", ")}`);
  return { from, to, group, limit: Math.min(Number(q.get("limit") ?? 50) || 50, 200) };
}

/**
 * GET …/edge/summary?from&to&group&limit: the request series over the range and the biggest values of one dimension.
 * `from` and `to` are epoch seconds; `group` is one of GROUPS.
 */
route("GET", `${O}/edge/summary`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const now = Date.now();
  const a = summaryArgs(q, now);
  if (a instanceof Response) return a;
  return json(summarize(edgeSamples(p[1]!, a.from, a.to, now), a.from, a.to, a.group, a.limit));
});
