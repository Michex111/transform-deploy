import { describe, expect, it } from "vitest";
import { CATALOG } from "@/api/mock/account-seed";
import { resetMock } from "@/api/mock";
import { db } from "@/api/mock/data";
import { PLATFORM_LIMITS } from "@/api/mock/platform";
import { DOCS } from "@/features/docs/content";
import { COMPARE, FACTS, PLANS, type PlanId } from "@/features/marketing/plans";

const ids: PlanId[] = ["hobby", "team", "scale"];

describe("the public plan sheet matches what the dashboard enforces", () => {
  it("limits equal the mock plan catalog", () => {
    resetMock();
    for (const id of ids) {
      const plan = db.plans.find((p) => p.id === id)!;
      const l = plan.limits;
      const p = PLATFORM_LIMITS[id]!;
      const f = FACTS[id];
      expect({
        services: f.services, domains: f.domains, diskGb: f.diskGb, concurrentBuilds: f.concurrentBuilds, buildsPerDay: f.buildsPerDay, edgeRps: f.edgeRps, logDays: f.logDays, metricsDays: f.metricsDays, shell: f.shell,
      }).toEqual({
        services: l.max_services, domains: l.max_domains, diskGb: l.disk_max_gb, concurrentBuilds: l.concurrent_builds, buildsPerDay: l.builds_per_day, edgeRps: l.edge_requests_per_sec, logDays: l.log_retention_days, metricsDays: l.metrics_retention_days, shell: l.shell,
      });
      expect({ r: f.firewallRules, rl: f.rateLimits, ip: f.ipBlocks, b: f.blobStores, s: f.sandboxes, m: f.sandboxMaxMin, n: f.notebooks, a: f.alerts, ao: f.alwaysOn, an: f.analytics, dp: f.protection }).toEqual({
        r: p.firewall.rules, rl: p.firewall.rate_limits, ip: p.firewall.ip_blocks, b: p.blob_stores, s: p.sandboxes, m: p.sandbox_max_min, n: p.notebooks, a: p.alerts, ao: p.always_on, an: p.analytics, dp: p.deployment_protection,
      });
    }
  });

  it("prices equal the billing catalog and the display name is Pro", () => {
    for (const c of CATALOG) {
      const card = PLANS.find((p) => p.id === c.plan)!;
      expect(card.monthly).toBe(c.price_cents / 100);
      expect(card.yearly).toBeCloseTo(c.annual_price_cents / 100, 1);
    }
    expect(PLANS.map((p) => p.name)).toEqual(["Hobby", "Pro", "Scale"]);
  });

  it("the comparison table has a row for every group and no empty cell", () => {
    expect(COMPARE.length).toBeGreaterThan(4);
    for (const g of COMPARE) for (const r of g.rows) for (const c of [r.hobby, r.team, r.scale]) expect(c === "" || c === undefined).toBe(false);
  });

  it("docs/limits.md quotes the same numbers", () => {
    const body = DOCS.find((d) => d.slug === "limits")!.body;
    const row = (label: string, ...v: (string | number)[]) => expect(body).toContain(`| ${label} | ${v.join(" | ")} |`);
    row("Services", FACTS.hobby.services, FACTS.team.services, FACTS.scale.services);
    row("Custom domains", FACTS.hobby.domains, FACTS.team.domains, FACTS.scale.domains);
    row("Firewall rules", FACTS.hobby.firewallRules, FACTS.team.firewallRules, FACTS.scale.firewallRules);
    row("Blob stores", FACTS.hobby.blobStores, FACTS.team.blobStores, FACTS.scale.blobStores);
    row("Sandboxes", FACTS.hobby.sandboxes, FACTS.team.sandboxes, FACTS.scale.sandboxes);
    row("Builds per day", "20", "200", "2,000");
  });
});
