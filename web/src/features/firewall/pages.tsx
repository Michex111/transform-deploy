import { lazyRouteComponent } from "@tanstack/react-router";
import type { ComponentType } from "react";

const FirewallAudit = lazyRouteComponent(() => import("./activity"), "FirewallAudit");
const FirewallBots = lazyRouteComponent(() => import("./activity"), "FirewallBots");
const FirewallPersistent = lazyRouteComponent(() => import("./activity"), "FirewallPersistent");
const FirewallTraffic = lazyRouteComponent(() => import("./activity"), "FirewallTraffic");
const FirewallOverview = lazyRouteComponent(() => import("./overview"), "FirewallOverview");
const FirewallRules = lazyRouteComponent(() => import("./rules"), "FirewallRules");

/** The built pages of the Firewall panel, by panel row (`""` is the overview). */
export const FIREWALL_PAGES: Record<string, ComponentType> = {
  "": FirewallOverview,
  rules: FirewallRules,
  "audit-log": FirewallAudit,
  "bot-management": FirewallBots,
  traffic: FirewallTraffic,
  "persistent-actions": FirewallPersistent,
};
