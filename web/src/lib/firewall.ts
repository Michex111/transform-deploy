/**
 * The firewall of a service environment: custom rules, IP blocks, system bypasses and bot settings. Changes are *staged* in a
 * draft and go live together when published; `diffConfig` turns the difference into the sentences the review dialog lists.
 */
import { actionError, groupsError, type ActionDef, type ActionValue, type Attr, type Groups } from "./conditions";

export interface FwRule {
  id: string;
  name: string;
  description: string;
  conditions: Groups;
  action: ActionValue;
  enabled: boolean;
}
export interface IpEntry {
  id: string;
  /** An address or a CIDR range. */
  ip: string;
  /** `*`, a hostname, or `*.example.com`. */
  host: string;
  note: string;
}
export interface BotSettings {
  protection: "off" | "log" | "challenge";
  ai: "allow" | "log" | "deny";
}
export interface FwConfig {
  rules: FwRule[];
  ip_blocks: IpEntry[];
  bypasses: IpEntry[];
  bots: BotSettings;
  /** The one managed ruleset: a list of known bad bots. */
  known_bad_bots: "off" | "log" | "deny";
}
export interface FwChange {
  id: string;
  text: string;
  /** ISO time the change was staged. */
  at: string;
}
export interface FwState {
  live: FwConfig;
  draft: FwConfig;
  changes: FwChange[];
  attack: { enabled: boolean; until: string | null };
}
export const emptyConfig = (): FwConfig => ({ rules: [], ip_blocks: [], bypasses: [], bots: { protection: "off", ai: "allow" }, known_bad_bots: "off" });

// -- what a rule can test and do ----------------------------------------------------------------------------------------
export const FW_ATTRS: Attr[] = [
  { id: "path", label: "Request Path", hint: "Normalized URL path of the request, without the query", placeholder: "e.g. /api, /signup/new" },
  { id: "raw_path", label: "Raw Path", hint: "The path exactly as sent, before normalizing" },
  { id: "method", label: "Method", hint: "HTTP method", options: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"] },
  { id: "ua", label: "User Agent", hint: "The User-Agent header" },
  { id: "header", label: "Request Header", hint: "The value of a header", keyed: true },
  { id: "query", label: "Query", hint: "The value of a query parameter", keyed: true },
  { id: "cookie", label: "Cookie", hint: "The value of a cookie", keyed: true },
  { id: "host", label: "Hostname", hint: "The host the request was sent to" },
  { id: "env", label: "Environment", hint: "The environment that served it", options: ["production", "staging", "preview"] },
  { id: "ip", label: "IP Address", hint: "Client IP address", placeholder: "e.g. 203.0.113.7" },
  { id: "protocol", label: "Protocol", hint: "HTTP version", options: ["HTTP/1.1", "HTTP/2", "HTTP/3"] },
  { id: "scheme", label: "Scheme", hint: "http or https", options: ["http", "https"] },
  { id: "country", label: "Country", hint: "Client country (two letters)", placeholder: "e.g. US" },
  { id: "bot_name", label: "Bot Name", hint: "A known bot, if it is one" },
  { id: "bot_category", label: "Bot Category", hint: "search_engine, ai_crawler, automation…" },
];

export const FW_ACTIONS: ActionDef[] = [
  { id: "log", label: "Log", hint: "Log traffic without taking further action", fields: [] },
  { id: "deny", label: "Deny", hint: "Block traffic from accessing your site", fields: [] },
  { id: "challenge", label: "Challenge", hint: "Verify traffic at a security checkpoint before allowing access", fields: [] },
  { id: "bypass", label: "Bypass", hint: "Skip the rules below this one", fields: [] },
  {
    id: "ratelimit",
    label: "Rate Limit",
    hint: "Limit how often one client can make requests",
    fields: [
      { id: "requests", label: "requests", placeholder: "100", default: "100" },
      { id: "window", label: "per seconds", placeholder: "60", default: "60" },
      { id: "key", label: "by", options: [{ value: "ip", label: "IP address" }, { value: "ip_path", label: "IP and path" }, { value: "header", label: "Header value" }] },
      { id: "then", label: "then", options: [{ value: "deny", label: "Deny" }, { value: "log", label: "Log" }] },
      { id: "persist", label: "and keep for (minutes)", placeholder: "optional", optional: true },
    ],
  },
  {
    id: "redirect",
    label: "Redirect",
    hint: "Send the client to another address",
    fields: [{ id: "location", label: "to", placeholder: "https://example.com/:path" }, { id: "status", label: "with", options: [{ value: "302", label: "302 - Found" }, { value: "301", label: "301 - Moved Permanently" }, { value: "307", label: "307 - Temporary Redirect" }, { value: "308", label: "308 - Permanent Redirect" }] }],
  },
];
export const actionLabel = (id: string) => FW_ACTIONS.find((a) => a.id === id)?.label ?? id;
export const isRateLimit = (r: FwRule) => r.action.action === "ratelimit";

/** The order the firewall applies things in (the Execution Order sheet lists these). */
export const EXEC_ORDER: { id: string; label: string; kind: "System Rules" | "Custom Rules"; hint: string }[] = [
  { id: "system", label: "System Rules", kind: "System Rules", hint: "DDoS mitigation and the bypasses you set for it." },
  { id: "attack", label: "Attack Challenge Mode", kind: "System Rules", hint: "Challenges every visitor while Attack Mode is on." },
  { id: "ip", label: "IP Blocking", kind: "Custom Rules", hint: "Denies the addresses you listed." },
  { id: "custom", label: "Custom Firewall Rules", kind: "Custom Rules", hint: "Your rules, from top to bottom." },
  { id: "bots", label: "Bot Management", kind: "Custom Rules", hint: "Bot Protection and AI Bots." },
  { id: "managed", label: "Managed Rulesets", kind: "Custom Rules", hint: "Known bad bots." },
];

// -- IP addresses -------------------------------------------------------------------------------------------------------
const v4 = (s: string): number | undefined => {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s);
  if (!m) return undefined;
  const parts = m.slice(1).map(Number);
  return parts.some((p) => p > 255) ? undefined : (((parts[0]! << 24) | (parts[1]! << 16) | (parts[2]! << 8) | parts[3]!) >>> 0);
};
/** What is wrong with an address or CIDR range ("203.0.113.7", "10.0.0.0/8"), if anything. Only IPv4 is understood. */
export function ipError(s: string): string | undefined {
  const [addr, bits, ...rest] = s.trim().split("/");
  if (!addr || rest.length) return "Enter an IP address or a CIDR range, like 203.0.113.0/24.";
  if (v4(addr) === undefined) return "That is not an IPv4 address.";
  if (bits !== undefined && !(/^\d{1,2}$/.test(bits) && Number(bits) >= 8 && Number(bits) <= 32)) return "The range length must be between /8 and /32.";
  return undefined;
}
export function ipIn(entry: string, ip: string): boolean {
  const [addr, bits] = entry.trim().split("/");
  const a = v4(addr ?? "");
  const b = v4(ip);
  if (a === undefined || b === undefined) return false;
  const n = bits === undefined ? 32 : Number(bits);
  const mask = n === 0 ? 0 : (~0 << (32 - n)) >>> 0;
  return ((a & mask) >>> 0) === ((b & mask) >>> 0);
}
export const hostError = (h: string) => (h.trim() === "*" || /^(\*\.)?([a-z0-9-]+\.)*[a-z0-9-]+$/i.test(h.trim()) ? undefined : "Use * for every host, a hostname, or a pattern like *.example.com.");
export const hostMatches = (pattern: string, host: string) => pattern === "*" || pattern === host || (pattern.startsWith("*.") && host.endsWith(pattern.slice(1)));

/** What is wrong with a rule, in words (the editor shows it and does not save). */
export function ruleError(r: Pick<FwRule, "name" | "conditions" | "action">): string | undefined {
  if (!r.name.trim()) return "Give the rule a name.";
  const g = groupsError(r.conditions, FW_ATTRS);
  if (g) return g;
  const a = actionError(r.action, FW_ACTIONS);
  if (a) return a;
  if (r.action.action === "ratelimit") {
    const { requests, window, persist } = r.action.params;
    if (!/^[1-9]\d*$/.test(requests ?? "")) return "Rate Limit: requests must be a whole number above zero.";
    if (!/^[1-9]\d*$/.test(window ?? "") || Number(window) > 86_400) return "Rate Limit: the window must be between 1 and 86400 seconds.";
    if (persist && !/^[1-9]\d*$/.test(persist)) return "Rate Limit: keep-for must be a whole number of minutes.";
  }
  if (r.action.action === "redirect" && !/^(https?:\/\/|\/)/.test(r.action.params.location ?? "")) return "Redirect: the address must start with http://, https:// or /.";
  return undefined;
}

// -- what changed --------------------------------------------------------------------------------------------------------
const ipText = (e: IpEntry) => `for host ${e.host} on IP ${e.ip}`;
const botName = (k: string, v: string) => `You set ${k} to ${v[0]!.toUpperCase()}${v.slice(1)}`;
/** The sentences that describe going from `live` to `draft`, in a stable order (the review dialog and the audit log use them). */
export function diffConfig(live: FwConfig, draft: FwConfig): { id: string; text: string }[] {
  const out: { id: string; text: string }[] = [];
  const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
  const lists = <T extends { id: string }>(key: string, a: T[], b: T[], created: (x: T) => string, deleted: (x: T) => string, updated: (x: T, was: T) => string) => {
    for (const x of b) {
      const was = a.find((y) => y.id === x.id);
      if (!was) out.push({ id: `${key}+${x.id}`, text: created(x) });
      else if (!same(was, x)) out.push({ id: `${key}~${x.id}`, text: updated(x, was) });
    }
    for (const x of a) if (!b.some((y) => y.id === x.id)) out.push({ id: `${key}-${x.id}`, text: deleted(x) });
  };
  lists("rule", live.rules, draft.rules, (r) => `You created rule “${r.name}”`, (r) => `You deleted rule “${r.name}”`, (r, was) => (was.enabled !== r.enabled && same({ ...was, enabled: r.enabled }, r) ? `You ${r.enabled ? "enabled" : "disabled"} rule “${r.name}”` : `You updated rule “${r.name}”`));
  const common = (a: FwRule[], b: FwRule[]) => a.filter((x) => b.some((y) => y.id === x.id)).map((x) => x.id).join();
  if (common(live.rules, draft.rules) !== common(draft.rules, live.rules)) out.push({ id: "rules-order", text: "You changed the order of the rules" });
  lists("ip", live.ip_blocks, draft.ip_blocks, (e) => `You created IP Blocking Rule ${ipText(e)}`, (e) => `You deleted IP Blocking Rule ${ipText(e)}`, (e) => `You updated IP Blocking Rule ${ipText(e)}`);
  lists("bypass", live.bypasses, draft.bypasses, (e) => `You created System Bypass Rule ${ipText(e)}`, (e) => `You deleted System Bypass Rule ${ipText(e)}`, (e) => `You updated System Bypass Rule ${ipText(e)}`);
  if (live.bots.protection !== draft.bots.protection) out.push({ id: "bots-protection", text: botName("Bot Protection", draft.bots.protection) });
  if (live.bots.ai !== draft.bots.ai) out.push({ id: "bots-ai", text: botName("AI Bots", draft.bots.ai) });
  if (live.known_bad_bots !== draft.known_bad_bots) out.push({ id: "managed", text: botName("the Known Bad Bots ruleset", draft.known_bad_bots) });
  return out;
}

/** What each decision is called in the charts, and how it is colored. */
export const FW_ACTIONS_SERIES = [
  { key: "allowed", label: "Allowed", color: "var(--ds-teal-700)" },
  { key: "denied", label: "Denied", color: "var(--ds-red-700)" },
  { key: "challenged", label: "Challenged", color: "var(--ds-amber-700)" },
  { key: "logged", label: "Logged", color: "var(--ds-blue-700)" },
  { key: "rate_limited", label: "Rate Limited", color: "var(--ds-purple-700)" },
] as const;
export type FwDecision = (typeof FW_ACTIONS_SERIES)[number]["key"];

export interface FwTraffic {
  from: number;
  to: number;
  step: number;
  series: ({ t: number } & Record<FwDecision, number>)[];
  totals: Record<FwDecision, number>;
  group: string;
  groups: { key: string; count: number; series: number[] }[];
}
export interface FwBots {
  total: number;
  bot_requests: number;
  series: { t: number; requests: number; bots: number }[];
  verified: { name: string; category: string; count: number; series: number[] }[];
  unknown: { name: string; category: string; count: number; series: number[] }[];
}
export interface FwAuditEntry {
  id: string;
  at: string;
  actor: string;
  kind: "rule" | "ip_block" | "bypass" | "bots" | "attack_mode" | "publish";
  text: string;
}
export interface PersistentAction {
  id: string;
  type: "rate_limit" | "rule";
  action: "deny" | "challenge";
  host: string;
  ip: string;
  start: string;
  end: string;
  requests: number;
}
export const AUDIT_KINDS: { value: FwAuditEntry["kind"]; label: string }[] = [
  { value: "rule", label: "Rule" },
  { value: "ip_block", label: "IP Block" },
  { value: "bypass", label: "Bypass" },
  { value: "bots", label: "Bots" },
  { value: "attack_mode", label: "Attack Mode" },
  { value: "publish", label: "Publish" },
];

/** All the firewall state of one service environment (what the mock keeps; the real control plane stores the same). */
export interface FwStore {
  live: FwConfig;
  draft: FwConfig;
  draft_at: string;
  attack: { enabled: boolean; until: string | null };
  audit: FwAuditEntry[];
  persistent: PersistentAction[];
}
