import type { components } from "@/api/schema";

type S = components["schemas"];
/**
 * Web Analytics, computed from the edge's own request log: no script on the page. A visitor is a client address plus its
 * browser, a page view is a GET for a page that succeeded, and bots are left out. Clicking a row in a card adds a filter.
 */
export const UTM_DIMENSIONS = ["utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content"] as const;
export const DIMENSIONS = ["page", "route", "hostname", "referrer", ...UTM_DIMENSIONS, "country", "device", "browser", "os"] as const;
export type Dimension = (typeof DIMENSIONS)[number];
export const DIM_LABEL: Record<Dimension, string> = { page: "Pages", route: "Routes", hostname: "Hostnames", referrer: "Referrers", utm_source: "UTM Source", utm_medium: "UTM Medium", utm_campaign: "UTM Campaign", utm_term: "UTM Term", utm_content: "UTM Content", country: "Countries", device: "Devices", browser: "Browsers", os: "Operating Systems" };
export const KPIS = ["visitors", "page_views", "bounce_rate"] as const;
export type Kpi = (typeof KPIS)[number];
export const KPI_LABEL: Record<Kpi, string> = { visitors: "Visitors", page_views: "Page Views", bounce_rate: "Bounce Rate" };

export type AnalyticsConfig = S["WebStatsConfig"];
export type KpiTotals = S["KpiTotals"];
export interface AnalyticsRow {
  key: string;
  visitors: number;
}
/** `rows` is keyed by every dimension. */
export type Analytics = Omit<S["Analytics"], "rows"> & { rows: Record<Dimension, AnalyticsRow[]> };

export interface Filter {
  dim: Dimension;
  value: string;
}
/** `country:US` items, each value URI-encoded, joined by commas: what `?filter=` holds. */
export const encodeFilters = (fs: Filter[]): string | undefined => (fs.length ? fs.map((f) => `${f.dim}:${encodeURIComponent(f.value)}`).join(",") : undefined);
export function decodeFilters(s: string | undefined): Filter[] {
  const out: Filter[] = [];
  for (const part of (s ?? "").split(",")) {
    const i = part.indexOf(":");
    const dim = part.slice(0, i) as Dimension;
    if (i > 0 && DIMENSIONS.includes(dim)) out.push({ dim, value: decodeURIComponent(part.slice(i + 1)) });
  }
  return out;
}

/** A change as the pill shows it: +12% / -3% / 0%. Undefined when there was nothing to compare with. */
export function change(now: number, before: number): { text: string; up: boolean } | undefined {
  if (before === 0) return now === 0 ? undefined : { text: "new", up: true };
  const p = Math.round(((now - before) / before) * 100);
  return { text: `${p > 0 ? "+" : ""}${p}%`, up: p >= 0 };
}
export const kpiText = (k: Kpi, v: number) => (k === "bounce_rate" ? `${Math.round(v * 100)}%` : Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(v));

/** What the browser says about itself, read from its User-Agent. Anything that is not a browser is "Other". */
export function parseUa(ua: string): { device: string; browser: string; os: string } {
  const os = /iPhone|iPad/.test(ua) ? "iOS" : /Android/.test(ua) ? "Android" : /Windows/.test(ua) ? "Windows" : /Mac OS X/.test(ua) ? "macOS" : /Linux/.test(ua) ? "Linux" : "Other";
  const browser = /Firefox\//.test(ua) ? "Firefox" : /Edg\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Other";
  const device = /iPhone|Android.*Mobile|Mobile/.test(ua) ? "Mobile" : /iPad|Tablet/.test(ua) ? "Tablet" : os === "Other" ? "Other" : "Desktop";
  return { device, browser, os };
}

/** Shown, faded, behind the "Enable" hero so a service that has not turned analytics on can see what it would get. */
export function demoAnalytics(): Analytics {
  const days = 14;
  const base = Math.floor(Date.UTC(2025, 0, 1) / 1000);
  const series = Array.from({ length: days }, (_, i) => {
    const v = Math.round(120 + 40 * Math.sin(i / 2) + i * 6);
    return { t: base + i * 86400, visitors: v, page_views: Math.round(v * 2.6), bounce_rate: 0.46 - i * 0.004 };
  });
  const sum = (k: "visitors" | "page_views") => series.reduce((a, s) => a + s[k], 0);
  const rows = (names: string[], top: number): AnalyticsRow[] => names.map((key, i) => ({ key, visitors: Math.round(top / (i + 1)) }));
  const totals = { visitors: sum("visitors"), page_views: sum("page_views"), bounce_rate: 0.42 };
  return {
    from: base,
    to: base + days * 86400,
    totals,
    previous: { visitors: Math.round(totals.visitors * 0.9), page_views: Math.round(totals.page_views * 0.95), bounce_rate: 0.45 },
    series,
    rows: {
      page: rows(["/", "/pricing", "/docs", "/blog/launch", "/login"], 900),
      route: rows(["/", "/pricing", "/docs/:page", "/blog/:slug", "/login"], 900),
      hostname: rows(["www.example.com", "docs.example.com"], 1200),
      referrer: rows(["Direct", "google.com", "github.com", "news.ycombinator.com"], 700),
      utm_source: rows(["newsletter", "twitter", "producthunt"], 300),
      utm_medium: rows(["email", "social", "referral"], 300),
      utm_campaign: rows(["launch", "spring-sale"], 260),
      utm_term: rows(["deploy-free", "portfolio-hosting"], 90),
      utm_content: rows(["hero-button", "footer-link"], 120),
      country: rows(["US", "DE", "GB", "IN", "FR"], 800),
      device: rows(["Desktop", "Mobile", "Tablet"], 1000),
      browser: rows(["Chrome", "Safari", "Firefox", "Edge"], 900),
      os: rows(["Windows", "macOS", "iOS", "Android", "Linux"], 600),
    },
  };
}
