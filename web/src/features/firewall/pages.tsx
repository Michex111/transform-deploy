import type { ComponentType } from "react";
import { FirewallAudit, FirewallBots, FirewallPersistent, FirewallTraffic } from "./activity";
import { FirewallOverview } from "./overview";
import { FirewallRules } from "./rules";

/** The built pages of the Firewall panel, by panel row (`""` is the overview). */
export const FIREWALL_PAGES: Record<string, ComponentType> = {
  "": FirewallOverview,
  rules: FirewallRules,
  "audit-log": FirewallAudit,
  "bot-management": FirewallBots,
  traffic: FirewallTraffic,
  "persistent-actions": FirewallPersistent,
};
