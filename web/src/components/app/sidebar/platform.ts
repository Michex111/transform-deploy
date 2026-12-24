import { paths } from "@/lib/paths";
import type { ServiceType } from "@/lib/service-type";
import type { NavCtx, PanelId, Scope } from "./nav";

/**
 * A row of a platform panel. Rows come in four kinds: a page (`to`, relative to the panel's base), a muted section heading,
 * an external link (↗), and a nested panel (a chevron row that pushes another panel; Back pops one level).
 */
export type PanelLink =
  | { label: string; to: string; exact?: boolean; scopes?: Scope[]; only?: ServiceType }
  | { heading: string; scopes?: Scope[]; only?: ServiceType }
  | { label: string; external: string }
  | { label: string; panel: PanelId };

export interface PanelSpec {
  title: string;
  /** The path segment the panel's pages live under. */
  area: string;
  /** `auto`: the service scope when a service is in the URL, otherwise the org. */
  base: "org" | "service" | "auto" | "store";
  links: PanelLink[];
}

const page = (label: string, to: string, scopes?: Scope[]): PanelLink => ({ label, to, scopes, exact: to === "" });
/** A page about what runs: a static site runs nothing, so its panel leaves it out. */
const running = (label: string, to: string): PanelLink => ({ label, to, only: "container" });

/**
 * The panels that are plain lists of pages (the ones with filters, logs and metrics, have their own components).
 * The same table makes the placeholder routes in router.tsx and the sidebar rows, so they cannot drift apart.
 */
export const PLATFORM_PANELS: Partial<Record<PanelId, PanelSpec>> = {
  observability: {
    title: "Observability",
    area: "observability",
    base: "auto",
    links: [
      page("Overview", ""),
      page("Query", "query"),
      page("Notebooks", "notebooks"),
      page("Alerts", "alerts"),
      { heading: "Compute", only: "container" },
      page("Services", "services"),
      running("Instances", "instances"),
      running("Disks", "disks"),
      page("Sandboxes", "sandboxes", ["org"]),
      { heading: "Edge" },
      page("Edge Requests", "edge-requests"),
      page("Caching", "caching"),
      page("Data Transfer", "data-transfer"),
      { heading: "Deployments" },
      page("Builds", "builds"),
      { heading: "Storage" },
      page("Blob", "blob"),
    ],
  },
  firewall: {
    title: "Firewall",
    area: "firewall",
    base: "service",
    links: [page("Overview", ""), page("Rules", "rules"), page("Audit Log", "audit-log"), page("Bot Management", "bot-management"), { heading: "Observability" }, page("Traffic", "traffic"), page("Persistent Actions", "persistent-actions")],
  },
  cdn: {
    title: "CDN",
    area: "cdn",
    base: "service",
    links: [page("Overview", ""), page("Caches", "caches"), page("Redirects", "redirects"), page("Routing Rules", "routing")],
  },
  store: {
    title: "Storage",
    area: "stores/blob",
    base: "store",
    links: [page("Manage Blobs", ""), { heading: "Database" }, page("Getting Started", "start"), page("Projects", "projects"), page("Keys", "keys"), page("Settings", "settings"), { heading: "Resources" }, { label: "Documentation", external: "/docs/storage" }, { label: "SDK", external: "/docs/storage#sdk" }],
  },
  sandboxes: {
    title: "Sandboxes",
    area: "sandboxes",
    base: "org",
    links: [page("Overview", ""), page("Snapshots", "snapshots")],
  },
};

export const scopeOfCtx = (c: NavCtx): Scope => (c.se ? "service" : c.projectId ? "project" : "org");

/** Where a panel's pages live for the scope in the URL (undefined when the panel does not exist there). */
export function panelBase(spec: PanelSpec, c: NavCtx): string | undefined {
  if (spec.base === "store") return c.sid ? paths.orgArea(c.org, `${spec.area}/${c.sid}`) : undefined;
  if (spec.base === "service" || (spec.base === "auto" && c.se)) return c.se && c.projectId ? paths.serviceArea(c.org, c.projectId, c.se, spec.area) : undefined;
  return paths.orgArea(c.org, spec.area);
}

/** The pages of a panel for a scope, with hrefs; `type` is the service's, in a service. Headings whose pages are all hidden are dropped. */
export function panelRows(spec: PanelSpec, c: NavCtx, type?: ServiceType) {
  const base = panelBase(spec, c);
  const scope = c.se && spec.base !== "org" ? "service" : "org";
  const rows: ({ kind: "heading"; label: string } | { kind: "page"; label: string; href: string; exact?: boolean } | { kind: "external"; label: string; href: string } | { kind: "panel"; label: string; panel: PanelId })[] = [];
  if (!base) return rows;
  for (const l of spec.links) {
    if ("heading" in l) {
      if ((!l.scopes || l.scopes.includes(scope)) && (!l.only || scope !== "service" || l.only === type)) rows.push({ kind: "heading", label: l.heading });
    } else if ("external" in l) rows.push({ kind: "external", label: l.label, href: l.external });
    else if ("panel" in l) rows.push({ kind: "panel", label: l.label, panel: l.panel });
    else if ((!l.scopes || l.scopes.includes(scope)) && (!l.only || scope !== "service" || l.only === type)) rows.push({ kind: "page", label: l.label, href: l.to ? `${base}/${l.to}` : base, exact: l.exact });
  }
  // A heading with no page under it (all hidden for this scope) is dropped.
  return rows.filter((r, i) => r.kind !== "heading" || (rows[i + 1] && rows[i + 1]!.kind !== "heading"));
}
