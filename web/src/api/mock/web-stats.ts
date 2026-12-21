/**
 * Web Analytics and Speed Insights of each service environment. Both read the same request log as everything else
 * (./edge.ts): a page view is a GET for a page that succeeded, from something that is not a bot. Speed Insights adds one
 * made-up report of the five timings per page view, seeded so the same view always has the same numbers.
 *
 * `web` (se-2) has both turned on, so there is something to look at; every other service starts with them off.
 */
import { DIMENSIONS, parseUa, type Analytics, type AnalyticsConfig, type AnalyticsRow, type Dimension, type KpiTotals } from "@/lib/analytics";
import { METRIC_DEFS, METRICS, NAV_TYPES, PERCENTILES, ratingOfScore, resOf, scoreOf, type Device, type Insights, type InsightsConfig, type InsightsRow, type MetricId, type MetricSummary, type NavType, type Pct } from "@/lib/insights";
import { db } from "./data";
import { edgeSamples, type EdgeSample } from "./edge";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}/service-envs/{id}";
const MIN = 60_000;
const known = (id: string) => Object.values(db.serviceEnvs).flat().some((e) => e.id === id);

export interface WebStore {
  analytics: AnalyticsConfig;
  insights: InsightsConfig;
}
const store = (id: string): WebStore =>
  (db.web[id] ??= {
    analytics: id === "se-2" ? { enabled: true, since: new Date(Date.now() - 30 * 86_400_000).toISOString() } : { enabled: false, since: null },
    insights: id === "se-2" ? { enabled: true, since: new Date(Date.now() - 30 * 86_400_000).toISOString() } : { enabled: false, since: null },
  });

function window(q: URLSearchParams, now: number): { from: number; to: number } | Response {
  const to = q.get("to") ? Number(q.get("to")) * 1000 : now;
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 7 * 86_400_000;
  return to > from ? { from, to } : problem(400, "Bad range", "to must be after from");
}

/** Page views: something a person looked at. */
const isView = (s: EdgeSample) => s.method === "GET" && s.status < 400 && !s.bot && !s.ua.startsWith("curl") && !/\.[a-z0-9]{2,5}$/i.test(s.path) && s.path !== "/healthz";
const views = (id: string, from: number, to: number, now: number) => edgeSamples(id, from, to, now).filter(isView);
const visitorOf = (s: EdgeSample) => `${s.ip}|${s.ua}`;

// -- config ---------------------------------------------------------------------------------------------------------------------
for (const kind of ["analytics", "insights"] as const) {
  const name = kind === "analytics" ? "Web Analytics" : "Speed Insights";
  const allowed = () => (kind === "analytics" ? limitsNow().analytics : limitsNow().speed_insights);
  route("GET", `${O}/${kind}/config`, ({ p }) => (known(p[1]!) ? json(store(p[1]!)[kind]) : problem(404, "Service environment not found")));
  route("PUT", `${O}/${kind}/config`, ({ p, body }) => {
    const deny = needs("admin");
    if (deny) return deny;
    if (!known(p[1]!)) return problem(404, "Service environment not found");
    const enabled = (body as { enabled?: unknown } | undefined)?.enabled;
    if (typeof enabled !== "boolean") return problem(400, "Bad request", "enabled must be true or false");
    if (enabled && !allowed()) return problem(409, "Not in your plan", `${name} is part of Pro.`);
    const s = store(p[1]!);
    if (s[kind].enabled !== enabled) {
      s[kind] = { enabled, since: enabled ? new Date().toISOString() : s[kind].since };
      audit(`${kind}.${enabled ? "enable" : "disable"}`, "service_env", p[1]!);
    }
    return json(s[kind]);
  });
}

const mulberry = (a: number) => () => {
  a |= 0;
  a = (a + 0x6d2b79f5) | 0;
  let t = Math.imul(a ^ (a >>> 15), 1 | a);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const hash = (s: string) => [...s].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7);

// -- analytics -------------------------------------------------------------------------------------------------------------------
/**
 * About a quarter of the mock's visits arrive through a campaign link. Which ones, and with what, comes from a hash of the
 * request itself, so the same visit always has the same parameters and nothing else in the stream changes.
 */
const UTM = { source: ["newsletter", "twitter", "producthunt"], medium: ["email", "social", "referral"], campaign: ["launch", "spring-sale"], term: ["deploy-free", "portfolio-hosting"], content: ["hero-button", "footer-link"] };
function utmOf(s: EdgeSample): Record<"utm_source" | "utm_medium" | "utm_campaign" | "utm_term" | "utm_content", string> | undefined {
  const h = Math.abs(hash(`${s.t}|${s.ip}|${s.path}`));
  if (h % 100 >= 26) return undefined;
  const at = (list: string[], n: number) => list[Math.floor(h / n) % list.length]!;
  return { utm_source: at(UTM.source, 3), utm_medium: at(UTM.medium, 3), utm_campaign: at(UTM.campaign, 7), utm_term: at(UTM.term, 11), utm_content: at(UTM.content, 13) };
}
const dimOf = (s: EdgeSample, d: Dimension): string => {
  switch (d) {
    case "page": return s.path;
    case "route": return s.route;
    case "hostname": return s.host;
    case "referrer": return s.referrer ? s.referrer.replace(/^https?:\/\/(www\.)?/, "").replace(/\/$/, "") : "Direct";
    case "country": return s.country;
    case "utm_source": case "utm_medium": case "utm_campaign": case "utm_term": case "utm_content": return utmOf(s)?.[d] ?? "";
    default: return parseUa(s.ua)[d];
  }
};
/**
 * A session is one visitor on one day. The mock stream is thinned and the visitor pool is small, so it cannot tell who looked
 * at one page; a seeded 45% of sessions count as bounces instead. The real routers count sessions with one page view.
 */
const DAY = 86_400_000;
const bounced = (key: string, t: number) => Math.abs(hash(`${key}|${Math.floor(t / DAY)}`)) % 100 < 45;
function totals(vs: EdgeSample[]): KpiTotals {
  const visitors = new Set<string>();
  const sessions = new Map<string, boolean>();
  let pv = 0;
  for (const s of vs) {
    visitors.add(visitorOf(s));
    sessions.set(`${visitorOf(s)}|${Math.floor(s.t / DAY)}`, bounced(visitorOf(s), s.t));
    pv += s.w;
  }
  const bounces = [...sessions.values()].filter(Boolean).length;
  return { visitors: visitors.size, page_views: pv, bounce_rate: sessions.size ? bounces / sessions.size : 0 };
}

route("GET", `${O}/analytics`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const cfg = store(p[1]!).analytics;
  if (!cfg.enabled) return problem(409, "Not enabled", "Web Analytics is off for this service.");
  const now = Date.now();
  const w = window(q, now);
  if (w instanceof Response) return w;
  const filters = (q.get("filter") ?? "").split(",").filter(Boolean).flatMap((f) => {
    const i = f.indexOf(":");
    const dim = f.slice(0, i) as Dimension;
    return i > 0 && DIMENSIONS.includes(dim) ? [{ dim, value: decodeURIComponent(f.slice(i + 1)) }] : [];
  });
  const since = cfg.since ? Date.parse(cfg.since) : 0;
  const pick = (from: number, to: number) => views(p[1]!, Math.max(from, since), to, now).filter((s) => filters.every((f) => dimOf(s, f.dim) === f.value));
  const { from, to } = w;
  const cur = pick(from, to);
  const len = to - from;
  const step = Math.max(60 * MIN, Math.ceil(len / 24 / (60 * MIN)) * 60 * MIN);
  const count = Math.ceil(len / step);
  const buckets = new Map<number, EdgeSample[]>();
  for (const s of cur) {
    const b = Math.min(count - 1, Math.floor((s.t - from) / step));
    (buckets.get(b) ?? buckets.set(b, []).get(b)!).push(s);
  }
  const series = Array.from({ length: count }, (_, i) => ({ t: Math.floor((from + i * step) / 1000), ...totals(buckets.get(i) ?? []) }));
  const rows = Object.fromEntries(
    DIMENSIONS.map((d) => {
      const per = new Map<string, Set<string>>();
      for (const s of cur) {
        const k = dimOf(s, d);
        if (k === "" && d.startsWith("utm_")) continue; // a visit without the parameter is not a row
        (per.get(k) ?? per.set(k, new Set()).get(k)!).add(visitorOf(s));
      }
      const list: AnalyticsRow[] = [...per.entries()].map(([key, set]) => ({ key, visitors: set.size })).sort((a, b) => b.visitors - a.visitors || a.key.localeCompare(b.key)).slice(0, 10);
      return [d, list];
    }),
  ) as Record<Dimension, AnalyticsRow[]>;
  const out: Analytics = { from: Math.floor(from / 1000), to: Math.floor(to / 1000), totals: totals(cur), previous: totals(pick(from - len, from)), series, rows };
  return json(out);
});

// -- speed insights --------------------------------------------------------------------------------------------------------------
const gauss = (r: () => number) => Math.sqrt(-2 * Math.log(1 - r())) * Math.cos(2 * Math.PI * r());

type V5 = Record<Exclude<MetricId, "res">, number>;
interface Report {
  t: number;
  w: number;
  route: string;
  path: string;
  country: string;
  nav: Exclude<NavType, "all">;
  device: Device;
  v: V5;
}
/** One report per page view. A route has its own base speed; phones are slower; a country adds a little latency. */
function reports(id: string, from: number, to: number, now: number): Report[] {
  return views(id, from, to, now).flatMap((s) => {
    const dev = parseUa(s.ua).device;
    if (dev === "Other") return [];
    const device: Device = dev === "Mobile" || dev === "Tablet" ? "mobile" : "desktop";
    const r = mulberry(hash(`${id}${s.route}`) ^ s.t);
    const b = mulberry(hash(s.route));
    const base = { fcp: 900 + b() * 1500, lcp: 1400 + b() * 2400, inp: 80 + b() * 300, cls: 0.02 + b() * 0.16, ttfb: 200 + b() * 1000 };
    const slow = device === "mobile" ? 1.5 : 1;
    const geo = s.country === "US" ? 1 : s.country === "IN" || s.country === "BR" ? 1.35 : 1.12;
    const n = () => Math.exp(gauss(r) * 0.4);
    const nav = r() < 0.7 ? "hard" : "soft";
    const soft = nav === "soft" ? 0.4 : 1;
    return [{ t: s.t, w: s.w, route: s.route, path: s.path, country: s.country, nav, device, v: { fcp: base.fcp * slow * geo * n() * soft, lcp: base.lcp * slow * geo * n() * soft, inp: base.inp * slow * n(), cls: base.cls * (device === "mobile" ? 1.2 : 1) * n(), ttfb: base.ttfb * geo * n() * soft } }];
  });
}
/** The value that `pct` percent of the weight is at or under. */
function percentile(xs: { v: number; w: number }[], pct: number): number {
  if (xs.length === 0) return 0;
  const sorted = [...xs].sort((a, b) => a.v - b.v);
  const total = sorted.reduce((a, x) => a + x.w, 0);
  let acc = 0;
  for (const x of sorted) {
    acc += x.w;
    if (acc >= (total * pct) / 100) return x.v;
  }
  return sorted[sorted.length - 1]!.v;
}
const valuesAt = (rs: Report[], pct: number): V5 => Object.fromEntries((Object.keys(METRIC_DEFS) as (keyof V5)[]).map((m) => [m, percentile(rs.map((r) => ({ v: r.v[m], w: r.w })), pct)])) as V5;
const metricAt = (rs: Report[], m: MetricId, pct: number) => (m === "res" ? resOf(valuesAt(rs, pct)) : percentile(rs.map((r) => ({ v: r.v[m], w: r.w })), pct));
const scoreFor = (m: MetricId, v: number) => (m === "res" ? Math.round(v) : scoreOf(m, v));

route("GET", `${O}/insights`, ({ p, q }) => {
  if (!known(p[1]!)) return problem(404, "Service environment not found");
  const cfg = store(p[1]!).insights;
  if (!cfg.enabled) return problem(409, "Not enabled", "Speed Insights is off for this service.");
  const now = Date.now();
  const w = window(q, now);
  if (w instanceof Response) return w;
  const device = (q.get("device") ?? "desktop") as Device;
  const metric = (q.get("metric") ?? "res") as MetricId;
  const pct = Number(q.get("pct") ?? 75) as Pct;
  const nav = (q.get("nav") ?? "all") as NavType;
  if (device !== "desktop" && device !== "mobile") return problem(400, "Bad device", "device must be desktop or mobile");
  if (!METRICS.includes(metric)) return problem(400, "Bad metric", `metric must be one of ${METRICS.join(", ")}`);
  if (!PERCENTILES.includes(pct)) return problem(400, "Bad percentile", `pct must be one of ${PERCENTILES.join(", ")}`);
  if (!NAV_TYPES.includes(nav)) return problem(400, "Bad navigation type", `nav must be one of ${NAV_TYPES.join(", ")}`);
  const since = cfg.since ? Date.parse(cfg.since) : 0;
  const { from, to } = w;
  const rs = reports(p[1]!, Math.max(from, since), to, now).filter((r) => r.device === device && (nav === "all" || r.nav === nav));
  const total = rs.reduce((a, r) => a + r.w, 0);
  const vals = valuesAt(rs, pct);
  const metrics: MetricSummary[] = METRICS.map((id) => {
    const dist = { good: 0, ni: 0, poor: 0 };
    for (const r of rs) dist[ratingOfScore(id === "res" ? resOf(r.v) : scoreOf(id, r.v[id]))] += r.w;
    const value = id === "res" ? resOf(vals) : vals[id];
    return { id, value, score: scoreFor(id, value), dist: total ? { good: dist.good / total, ni: dist.ni / total, poor: dist.poor / total } : { good: 0, ni: 0, poor: 0 } };
  });
  const step = Math.max(60 * MIN, Math.ceil((to - from) / 24 / (60 * MIN)) * 60 * MIN);
  const bucket = new Map<number, Report[]>();
  const count = Math.ceil((to - from) / step);
  for (const r of rs) {
    const b = Math.min(count - 1, Math.floor((r.t - from) / step));
    (bucket.get(b) ?? bucket.set(b, []).get(b)!).push(r);
  }
  const series = Array.from({ length: count }, (_, i) => ({ t: Math.floor((from + i * step) / 1000), value: bucket.get(i)?.length ? metricAt(bucket.get(i)!, metric, pct) : null }));
  const groupBy = (key: (r: Report) => string): InsightsRow[] => {
    const g = new Map<string, Report[]>();
    for (const r of rs) (g.get(key(r)) ?? g.set(key(r), []).get(key(r))!).push(r);
    return [...g.entries()].map(([k, list]) => { const value = metricAt(list, metric, pct); return { key: k, value, score: scoreFor(metric, value), samples: list.reduce((a, r) => a + r.w, 0) }; }).sort((a, b) => b.samples - a.samples);
  };
  const out: Insights = { from: Math.floor(from / 1000), to: Math.floor(to / 1000), device, metric, pct, samples: total, metrics, series, routes: groupBy((r) => r.route), paths: groupBy((r) => r.path), countries: groupBy((r) => r.country) };
  return json(out);
});
