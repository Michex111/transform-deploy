/**
 * The public plan sheet. DRAFT prices from Business_strategy.md §4. The numeric limits below must equal what the dashboard
 * enforces (src/api/mock/data.ts, platform.ts, account-seed.ts): tests/marketing/plans.test.ts fails when they drift.
 */
export type PlanId = "hobby" | "team" | "scale";

export interface PlanFacts {
  services: number;
  domains: number;
  diskGb: number;
  concurrentBuilds: number;
  buildsPerDay: number;
  edgeRps: number;
  logDays: number;
  metricsDays: number;
  firewallRules: number;
  rateLimits: number;
  ipBlocks: number;
  blobStores: number;
  sandboxes: number;
  sandboxMaxMin: number;
  notebooks: number;
  alerts: number;
  shell: boolean;
  alwaysOn: boolean;
  analytics: boolean;
  protection: boolean;
}

export const FACTS: Record<PlanId, PlanFacts> = {
  hobby: { services: 3, domains: 3, diskGb: 1, concurrentBuilds: 1, buildsPerDay: 20, edgeRps: 20, logDays: 3, metricsDays: 3, firewallRules: 3, rateLimits: 1, ipBlocks: 10, blobStores: 1, sandboxes: 1, sandboxMaxMin: 60, notebooks: 0, alerts: 0, shell: false, alwaysOn: false, analytics: false, protection: false },
  team: { services: 25, domains: 25, diskGb: 20, concurrentBuilds: 3, buildsPerDay: 200, edgeRps: 200, logDays: 14, metricsDays: 30, firewallRules: 40, rateLimits: 5, ipBlocks: 100, blobStores: 5, sandboxes: 10, sandboxMaxMin: 300, notebooks: 20, alerts: 10, shell: true, alwaysOn: true, analytics: true, protection: true },
  scale: { services: 200, domains: 200, diskGb: 200, concurrentBuilds: 10, buildsPerDay: 2000, edgeRps: 2000, logDays: 30, metricsDays: 90, firewallRules: 100, rateLimits: 20, ipBlocks: 500, blobStores: 25, sandboxes: 50, sandboxMaxMin: 300, notebooks: 100, alerts: 50, shell: true, alwaysOn: true, analytics: true, protection: true },
};

export interface PlanCard {
  id: PlanId;
  name: string;
  /** Dollars per month billed monthly. */
  monthly: number;
  /** Dollars per month billed yearly (two months free). */
  yearly: number;
  tagline: string;
  cta: string;
  popular?: boolean;
  highlights: string[];
}

export const PLANS: PlanCard[] = [
  {
    id: "hobby",
    name: "Hobby",
    monthly: 0,
    yearly: 0,
    tagline: "For portfolios and side projects.",
    cta: "Start for free",
    highlights: ["Services sleep when idle and wake in milliseconds", `${FACTS.hobby.services} services and ${FACTS.hobby.domains} custom domains`, "Firewall, logs, one blob store and a sandbox", "No credit card"],
  },
  {
    id: "team",
    name: "Pro",
    monthly: 12,
    yearly: 10,
    tagline: "For projects that should never sleep.",
    cta: "Upgrade to Pro",
    popular: true,
    highlights: ["Everything in Hobby", "Always-on option for your services", `${FACTS.team.services} services, ${FACTS.team.diskGb} GB disks, shell access`, "Observability Plus, Web Analytics, Speed Insights", "One price per team, not per seat"],
  },
  {
    id: "scale",
    name: "Scale",
    monthly: 49,
    yearly: Math.round((49 * 10 * 100) / 12) / 100,
    tagline: "For teams with real traffic.",
    cta: "Choose Scale",
    highlights: ["Everything in Pro", `${FACTS.scale.services} services and ${FACTS.scale.diskGb} GB disks`, `${FACTS.scale.metricsDays}-day metrics, ${FACTS.scale.logDays}-day logs`, "10 concurrent builds", "Priority support"],
  },
];

export type Cell = string | boolean;
export interface CompareRow {
  label: string;
  hobby: Cell;
  team: Cell;
  scale: Cell;
}
export interface CompareGroup {
  group: string;
  rows: CompareRow[];
}

const per = (f: (x: PlanFacts) => Cell): Pick<CompareRow, "hobby" | "team" | "scale"> => ({ hobby: f(FACTS.hobby), team: f(FACTS.team), scale: f(FACTS.scale) });
const n = (f: (x: PlanFacts) => number, unit = "") => per((x) => `${f(x).toLocaleString("en-US")}${unit}`);
const days = (f: (x: PlanFacts) => number) => per((x) => (f(x) === 0 ? false : `${f(x)} days`));

export const COMPARE: CompareGroup[] = [
  {
    group: "Compute",
    rows: [
      { label: "Services", ...n((x) => x.services) },
      { label: "Instance sizes", hobby: "nano", team: "nano to medium", scale: "nano to large" },
      { label: "Sleep when idle", hobby: "After 15 min", team: "Optional always-on", scale: "Optional always-on" },
      { label: "Wake from sleep", hobby: "Milliseconds", team: "Milliseconds", scale: "Milliseconds" },
      { label: "Concurrent builds", ...n((x) => x.concurrentBuilds) },
      { label: "Builds per day", ...n((x) => x.buildsPerDay) },
      { label: "Service shell", ...per((x) => x.shell) },
    ],
  },
  {
    group: "Domains and network",
    rows: [
      { label: "Custom domains", ...n((x) => x.domains) },
      { label: "Edge requests per second", ...n((x) => x.edgeRps) },
      { label: "Disk per service", ...n((x) => x.diskGb, " GB") },
    ],
  },
  {
    group: "Storage and sandboxes",
    rows: [
      { label: "Blob stores", ...n((x) => x.blobStores) },
      { label: "S3-compatible access keys", hobby: true, team: true, scale: true },
      { label: "Sandboxes", ...n((x) => x.sandboxes) },
      { label: "Longest sandbox run", ...n((x) => x.sandboxMaxMin, " min") },
    ],
  },
  {
    group: "Security",
    rows: [
      { label: "Firewall rules", ...n((x) => x.firewallRules) },
      { label: "Rate limits", ...n((x) => x.rateLimits) },
      { label: "IP blocks", ...n((x) => x.ipBlocks) },
      { label: "Deployment protection", ...per((x) => x.protection) },
    ],
  },
  {
    group: "Observability",
    rows: [
      { label: "Log retention", ...days((x) => x.logDays) },
      { label: "Metrics retention", ...days((x) => x.metricsDays) },
      { label: "Notebooks", ...per((x) => (x.notebooks === 0 ? false : String(x.notebooks))) },
      { label: "Alerts", ...per((x) => (x.alerts === 0 ? false : String(x.alerts))) },
      { label: "Web Analytics and Speed Insights", ...per((x) => x.analytics) },
    ],
  },
  {
    group: "Billing and support",
    rows: [
      { label: "Spend limit", hobby: "Fixed", team: "You set it", scale: "You set it" },
      { label: "Support", hobby: "Community", team: "Email", scale: "Priority" },
    ],
  },
];

export const FAQ: { q: string; a: string }[] = [
  { q: "Is the free plan really free?", a: "Yes. Hobby has no trial, no card and no end date. When you reach a limit, the dashboard says so and offers Pro. It never bills you without a card on file." },
  { q: "What does \"wakes in milliseconds\" mean?", a: "Idle services sleep to save resources. The next request wakes the service while the edge holds the request, so visitors are not dropped. You can see every wake in Observability, with p50 and p95 times." },
  { q: "Why is Pro priced per team?", a: "Side projects have one owner and a few friends. One price covers the whole team, and people who only read the dashboard are viewers." },
  { q: "What happens if I hit my spend limit?", a: "Services keep running up to the limit. At the limit you can pause projects automatically instead of paying more. The limit is on by default." },
  { q: "Can I take my data with me?", a: "Yes. Blob stores speak S3, so any S3 tool can read and write them with your access keys. Your services are plain containers or static sites described by transform.yaml." },
  { q: "Are these prices final?", a: "No. Prices on this page are a draft and may change before launch." },
];
