/** What each plan includes of the platform areas (the dashboard shows used / limit and locks what the plan lacks). */
import type { PlatformLimits } from "../platform";
import { db } from "./data";
import { json, route } from "./router";

export const PLATFORM_LIMITS: Record<string, PlatformLimits> = {
  hobby: { firewall: { rules: 3, rate_limits: 1, ip_blocks: 10, bypasses: 0 }, routing_rules: 10, redirects: 0, notebooks: 0, alerts: 0, blob_stores: 1, sandboxes: 1, pro_ranges: false, observability_plus: false, analytics: false, speed_insights: false, always_on: false, sleep_after_max_min: 15, deployment_protection: false, sandbox_max_min: 60 },
  team: { firewall: { rules: 40, rate_limits: 5, ip_blocks: 100, bypasses: 10 }, routing_rules: 100, redirects: 1000, notebooks: 20, alerts: 10, blob_stores: 5, sandboxes: 10, pro_ranges: true, observability_plus: true, analytics: true, speed_insights: true, always_on: true, sleep_after_max_min: 60, deployment_protection: true, sandbox_max_min: 300 },
  scale: { firewall: { rules: 100, rate_limits: 20, ip_blocks: 500, bypasses: 50 }, routing_rules: 1000, redirects: 10000, notebooks: 100, alerts: 50, blob_stores: 25, sandboxes: 50, pro_ranges: true, observability_plus: true, analytics: true, speed_insights: true, always_on: true, sleep_after_max_min: 60, deployment_protection: true, sandbox_max_min: 300 },
};
export const limitsNow = (): PlatformLimits => PLATFORM_LIMITS[db.planId] ?? PLATFORM_LIMITS.hobby!;

route("GET", "/api/v1/orgs/{org}/platform-limits", () => json({ plan: db.planId, limits: limitsNow() }), 60);
