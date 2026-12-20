/**
 * Speed Insights: how fast the pages feel to real visitors. A page reports five timings (the Core Web Vitals and two more);
 * each is judged good, needs improvement or poor against fixed thresholds, and the Real Experience Score (RES, 0 to 100)
 * blends them. All numbers are the 75th percentile unless you pick another.
 */
export const METRICS = ["res", "fcp", "lcp", "inp", "cls", "ttfb"] as const;
export type MetricId = (typeof METRICS)[number];
export const PERCENTILES = [75, 90, 95, 99] as const;
export type Pct = (typeof PERCENTILES)[number];
export const NAV_TYPES = ["all", "hard", "soft"] as const;
export type NavType = (typeof NAV_TYPES)[number];
export type Device = "desktop" | "mobile";

export interface MetricDef {
  id: MetricId;
  label: string;
  short: string;
  /** Up to this is good; past `poor` is poor. Milliseconds, or a unitless score for CLS. */
  good: number;
  poor: number;
  /** Weight in the RES. */
  weight: number;
}
export const METRIC_DEFS: Record<Exclude<MetricId, "res">, MetricDef> = {
  fcp: { id: "fcp", label: "First Contentful Paint", short: "FCP", good: 1800, poor: 3000, weight: 0.15 },
  lcp: { id: "lcp", label: "Largest Contentful Paint", short: "LCP", good: 2500, poor: 4000, weight: 0.3 },
  inp: { id: "inp", label: "Interaction to Next Paint", short: "INP", good: 200, poor: 500, weight: 0.3 },
  cls: { id: "cls", label: "Cumulative Layout Shift", short: "CLS", good: 0.1, poor: 0.25, weight: 0.15 },
  ttfb: { id: "ttfb", label: "Time to First Byte", short: "TTFB", good: 800, poor: 1800, weight: 0.1 },
};
export const METRIC_LABEL: Record<MetricId, string> = { res: "Real Experience Score", ...Object.fromEntries(Object.values(METRIC_DEFS).map((d) => [d.id, d.label])) } as Record<MetricId, string>;

/** 90 to 100 is good, 50 to 90 needs improvement, under 50 is poor. Linear inside each band. */
export function scoreOf(m: Exclude<MetricId, "res">, v: number): number {
  const { good, poor } = METRIC_DEFS[m];
  if (v <= good) return Math.round(100 - 10 * (v / good));
  if (v <= poor) return Math.round(90 - 40 * ((v - good) / (poor - good)));
  return Math.max(0, Math.round(50 - 50 * ((v - poor) / poor)));
}
export const resOf = (values: Record<Exclude<MetricId, "res">, number>) => Math.round(Object.values(METRIC_DEFS).reduce((a, d) => a + d.weight * scoreOf(d.id as Exclude<MetricId, "res">, values[d.id as Exclude<MetricId, "res">]), 0));
export type Rating = "good" | "ni" | "poor";
export const ratingOfScore = (s: number): Rating => (s >= 90 ? "good" : s >= 50 ? "ni" : "poor");
export const RATING_LABEL: Record<Rating, string> = { poor: "Poor", ni: "Needs Improvement", good: "Great" };
export const RATING_COLOR: Record<Rating, string> = { poor: "var(--ds-red-700)", ni: "var(--ds-amber-700)", good: "var(--ds-teal-700)" };

export function valueText(m: MetricId, v: number): string {
  if (m === "res") return String(Math.round(v));
  if (m === "cls") return v.toFixed(2);
  return v >= 1000 ? `${(v / 1000).toFixed(2)}s` : `${Math.round(v)}ms`;
}

export interface MetricSummary {
  id: MetricId;
  /** The value at the chosen percentile (for RES, the score). */
  value: number;
  score: number;
  /** Share of samples that are good, need improvement, poor: they add up to 1. */
  dist: { good: number; ni: number; poor: number };
}
export interface InsightsRow {
  key: string;
  /** The metric at the chosen percentile for this route, path or country. */
  value: number;
  score: number;
  samples: number;
}
export interface Insights {
  from: number;
  to: number;
  device: Device;
  metric: MetricId;
  pct: Pct;
  samples: number;
  metrics: MetricSummary[];
  series: { t: number; value: number | null }[];
  routes: InsightsRow[];
  paths: InsightsRow[];
  countries: InsightsRow[];
}
export interface InsightsConfig {
  enabled: boolean;
  since: string | null;
}

export const FRAMEWORKS = ["Next.js", "SvelteKit", "Remix", "Astro", "Nuxt", "Vue.js", "React", "Other"] as const;
/** The script is served by the edge router itself, so there is nothing to install. */
export const SNIPPET = `<script defer src="/_transform/insights.js"></script>`;
export const SNIPPETS: Record<string, string> = {
  "Next.js": `// app/layout.tsx\nimport Script from "next/script";\n\nexport default function Layout({ children }) {\n  return (\n    <html>\n      <body>\n        {children}\n        <Script src="/_transform/insights.js" strategy="afterInteractive" />\n      </body>\n    </html>\n  );\n}`,
  Other: `<!-- before </body> -->\n${SNIPPET}`,
};
export const snippetFor = (fw: string) => SNIPPETS[fw] ?? `<!-- ${fw}: add this to your root template -->\n${SNIPPET}`;
