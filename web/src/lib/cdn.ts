/**
 * The CDN of a service environment: cache purges, redirects, and routing rules (rewrites, redirects, header and status changes
 * the edge applies before the service sees the request). Redirects and routing rules take effect at once, with no deploy.
 */
import { actionError, groupsError, type ActionDef, type ActionValue, type Attr, type Groups } from "./conditions";

// -- redirects -----------------------------------------------------------------------------------------------------------
export const REDIRECT_STATUSES = [301, 302, 307, 308] as const;
export type RedirectStatus = (typeof REDIRECT_STATUSES)[number];
export const STATUS_LABEL: Record<number, string> = { 301: "301 - Moved Permanently", 302: "302 - Found", 307: "307 - Temporary Redirect", 308: "308 - Permanent Redirect" };

export interface Redirect {
  id: string;
  /** A path pattern: `/old`, `/blog/:slug`, `/docs/*`. */
  source: string;
  /** A path on this site, or a full address. May use the source's `:params`. */
  destination: string;
  status: RedirectStatus;
  case_sensitive: boolean;
}
export const isTarget = (s: string) => /^(\/|https?:\/\/)\S*$/.test(s);
export function redirectError(r: Pick<Redirect, "source" | "destination" | "status">): string | undefined {
  if (!/^\/\S*$/.test(r.source.trim())) return "The source must be a path starting with /, like /old-page.";
  if (!isTarget(r.destination.trim())) return "The destination must be a path starting with / or an address starting with http:// or https://.";
  if (!REDIRECT_STATUSES.includes(r.status)) return "The status must be 301, 302, 307 or 308.";
  if (r.source.trim() === r.destination.trim()) return "A redirect cannot point at itself.";
  return undefined;
}
/** `source,destination,status[,case_sensitive]` per line; a header line is skipped. Returns the redirects, or what is wrong and on which line. */
export function parseRedirectCsv(text: string): { items: Omit<Redirect, "id">[] } | { error: string } {
  const items: Omit<Redirect, "id">[] = [];
  const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  for (const [i, line] of lines.entries()) {
    const [source = "", destination = "", status = "308", cs = "false"] = line.split(",").map((x) => x.trim());
    if (i === 0 && source.toLowerCase() === "source") continue;
    const r = { source, destination, status: Number(status) as RedirectStatus, case_sensitive: cs.toLowerCase() === "true" };
    const e = redirectError(r);
    if (e) return { error: `Line ${i + 1}: ${e}` };
    items.push(r);
  }
  return items.length ? { items } : { error: "There are no redirects in that text." };
}

// -- routing rules ---------------------------------------------------------------------------------------------------------
export const ROUTE_ATTRS: Attr[] = [
  { id: "path", label: "Request Path", hint: "The URL path, without the query", placeholder: "e.g. /blog/:slug, /docs/*" },
  { id: "host", label: "Hostname", hint: "The host the request was sent to" },
  { id: "method", label: "Method", hint: "HTTP method", options: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"] },
  { id: "header", label: "Request Header", hint: "The value of a header", keyed: true },
  { id: "query", label: "Query", hint: "The value of a query parameter", keyed: true },
  { id: "cookie", label: "Cookie", hint: "The value of a cookie", keyed: true },
];

const ST = [301, 302, 307, 308].map((s) => ({ value: String(s), label: STATUS_LABEL[s]! }));
export const ROUTE_ACTIONS: ActionDef[] = [
  { id: "rewrite", label: "Rewrite", hint: "Serve another path without changing the address", fields: [{ id: "to", label: "to", placeholder: "/new-path" }] },
  { id: "redirect", label: "Redirect", hint: "Send the client to another address", fields: [{ id: "to", label: "to", placeholder: "Destination URL" }, { id: "status", label: "with", options: ST, default: "302" }] },
  { id: "status", label: "Set Status Code", hint: "Answer with this status", fields: [{ id: "code", label: "to", placeholder: "404" }] },
  { id: "response_header", label: "Modify Response Headers", hint: "Set a header on the response", fields: [{ id: "name", label: "set", placeholder: "X-Frame-Options" }, { id: "value", label: "to", placeholder: "DENY" }] },
  { id: "request_header", label: "Modify Request Headers", hint: "Set a header the service receives", fields: [{ id: "name", label: "set", placeholder: "X-Forwarded-Region" }, { id: "value", label: "to", placeholder: "eu" }] },
  { id: "request_query", label: "Modify Request Query", hint: "Set a query parameter the service receives", fields: [{ id: "name", label: "set", placeholder: "ref" }, { id: "value", label: "to", placeholder: "edge" }] },
];
/** The groups of the "filter by type" menu: a rule is in a group when any of its actions is. */
export const ROUTE_TYPES: { value: string; label: string; actions: string[] }[] = [
  { value: "rewrite", label: "Rewrite", actions: ["rewrite"] },
  { value: "redirect", label: "Redirect", actions: ["redirect"] },
  { value: "status", label: "Status code", actions: ["status"] },
  { value: "headers", label: "Headers", actions: ["response_header", "request_header"] },
  { value: "query", label: "Query", actions: ["request_query"] },
];
export const routeActionLabel = (id: string) => ROUTE_ACTIONS.find((a) => a.id === id)?.label ?? id;

export interface RoutingRule {
  id: string;
  name: string;
  description: string;
  enabled: boolean;
  conditions: Groups;
  /** Path conditions compare upper and lower case as different. */
  case_sensitive: boolean;
  /** Applied in order. */
  actions: ActionValue[];
}
export const HEADER_NAME = /^[A-Za-z0-9-]+$/;
export function routeActionError(a: ActionValue): string | undefined {
  const e = actionError(a, ROUTE_ACTIONS);
  if (e) return e;
  const p = a.params;
  if (a.action === "rewrite" && !isTarget(p.to ?? "")) return "Rewrite: the destination must start with /, http:// or https://.";
  if (a.action === "redirect") {
    if (!isTarget(p.to ?? "")) return "Redirect: the destination must start with /, http:// or https://.";
    if (!REDIRECT_STATUSES.includes(Number(p.status) as RedirectStatus)) return "Redirect: the status must be 301, 302, 307 or 308.";
  }
  if (a.action === "status" && !(/^\d{3}$/.test(p.code ?? "") && Number(p.code) >= 100 && Number(p.code) <= 599)) return "Set Status Code: use a code from 100 to 599.";
  if (a.action.endsWith("header") || a.action === "request_query") {
    if (a.action !== "request_query" && !HEADER_NAME.test(p.name ?? "")) return "Header names use letters, numbers and hyphens.";
  }
  return undefined;
}
export function routeError(r: Pick<RoutingRule, "name" | "conditions" | "actions">): string | undefined {
  if (!r.name.trim()) return "Give the rule a name.";
  const c = groupsError(r.conditions, ROUTE_ATTRS);
  if (c) return c;
  if (r.actions.length === 0) return "Add at least one action.";
  for (const a of r.actions) {
    const e = routeActionError(a);
    if (e) return e;
  }
  return undefined;
}
/** A short summary of a rule's actions for its row: "Redirect to /pricing (308)". */
export function describeActions(actions: ActionValue[]): string {
  return actions
    .map((a) => {
      const p = a.params;
      switch (a.action) {
        case "rewrite": return `Rewrite to ${p.to}`;
        case "redirect": return `Redirect to ${p.to} (${p.status})`;
        case "status": return `Respond ${p.code}`;
        case "response_header": return `Set response header ${p.name}`;
        case "request_header": return `Set request header ${p.name}`;
        case "request_query": return `Set query ${p.name}`;
        default: return a.action;
      }
    })
    .join(", ");
}

export interface RoutingHistoryEntry {
  id: string;
  at: string;
  actor: string;
  text: string;
}

// -- cache purges ------------------------------------------------------------------------------------------------------------
export type PurgeKind = "tag" | "path" | "all";
export type PurgeLayer = "edge" | "origin";
export interface Purge {
  id: string;
  at: string;
  actor: string;
  kind: PurgeKind;
  /** The tags or path prefixes; empty for "all". */
  targets: string[];
  /** Which layer "all" cleared; tags and paths always clear the edge cache. */
  layer: PurgeLayer;
}
export const PURGE_KINDS: { value: PurgeKind; title: string; description: string }[] = [
  { value: "tag", title: "Cache Tag", description: "Purge responses the service tagged with a Cache-Tag header." },
  { value: "path", title: "Path prefix", description: "Purge one path, or everything under a path ending in /." },
  { value: "all", title: "All content", description: "Purge everything in a cache layer. The next requests are slow." },
];
export const LAYERS: { value: PurgeLayer; title: string; description: string }[] = [
  { value: "edge", title: "Edge cache", description: "Responses kept at the edge routers." },
  { value: "origin", title: "Static origin", description: "Built files of a static site kept by its host." },
];
export const splitList = (s: string) => [...new Set(s.split(",").map((x) => x.trim()).filter(Boolean))];
export function purgeError(kind: PurgeKind, text: string): string | undefined {
  if (kind === "all") return undefined;
  const xs = splitList(text);
  if (xs.length === 0) return kind === "tag" ? "Enter at least one cache tag." : "Enter at least one path.";
  if (xs.length > 16) return "Purge at most 16 at a time.";
  if (kind === "path" && xs.some((x) => !x.startsWith("/"))) return "Paths start with /.";
  return undefined;
}
export const purgeText = (p: Pick<Purge, "kind" | "targets" | "layer">) => (p.kind === "all" ? `All content (${p.layer === "edge" ? "edge cache" : "static origin"})` : `${p.kind === "tag" ? "Tags" : "Paths"}: ${p.targets.join(", ")}`);

// -- what the pages show --------------------------------------------------------------------------------------------------------
export interface CdnShare {
  name: string;
  requests: number;
  share: number;
}
export interface CdnSummary {
  from: number;
  to: number;
  routers: CdnShare[];
  hosts: CdnShare[];
  requests: { total: number; error_rate: number; ttfb_p90: number; series: number[]; errors: number[]; ttfb: number[] };
  caching: { hit_rate: number; hits: number; misses: number; bypasses: number; hit_series: number[]; miss_series: number[]; bypass_series: number[] };
  static: { requests: number; bytes: number; series: number[]; top: { path: string; requests: number; bytes: number }[] };
}

/** The stages a request passes through, in order (the Routing Order sheet lists these, so it has to be true). */
export const ROUTING_ORDER = [
  { id: "firewall", label: "Firewall", hint: "Rules and Attack Mode. A denied request stops here." },
  { id: "redirects", label: "Redirects", hint: "Your redirects, first match wins." },
  { id: "routing", label: "Routing Rules", hint: "Your routing rules, from top to bottom; rules whose actions rewrite or redirect end the chain." },
  { id: "cache", label: "Cache", hint: "A cached response is served from the edge." },
  { id: "service", label: "Service", hint: "Everything else goes to your service." },
] as const;
export const CACHE_ORDER = [
  { id: "edge", label: "Edge cache", hint: "Checked at the router that took the request." },
  { id: "static", label: "Static site", hint: "Built files, for services that serve a static site." },
  { id: "origin", label: "Service", hint: "A miss goes to the service, and the response is cached if it allows it." },
] as const;

/** What the mock keeps per service environment. */
export interface CdnStore {
  redirects: Redirect[];
  routes: RoutingRule[];
  history: RoutingHistoryEntry[];
  purges: Purge[];
}
