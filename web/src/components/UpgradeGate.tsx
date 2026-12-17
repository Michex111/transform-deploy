import type { ReactNode } from "react";
import { usePlan } from "../api/hooks";
import type { PlanFeature } from "../api/types";
import { Loading, ProblemBanner } from "./ui";

/** The words for each flag, so the prompt says what the person would get. */
const names: Record<PlanFeature, string> = {
  shell: "Shell access to running services",
  disk: "Persistent disks",
};

/**
 * Shows its children when the organization's plan includes `feature`, and an upgrade prompt
 * when it does not. The flags come from GET /orgs/{org}/plan, the same document the server
 * enforces, so the page never offers what the API would refuse.
 */
export function UpgradeGate({ org, feature, children }: { org: string; feature: PlanFeature; children: ReactNode }) {
  const plan = usePlan(org);
  if (plan.isPending) return <Loading what="Checking your plan" />;
  if (plan.error) return <ProblemBanner error={plan.error} />;
  if (plan.data.features[feature]) return <>{children}</>;
  return (
    <section className="upgrade" aria-labelledby="upgrade-title">
      <h2 id="upgrade-title">{names[feature]} is not part of the {plan.data.plan.name} plan</h2>
      <p>Ask a platform administrator to move this organization to a plan that includes it.</p>
    </section>
  );
}
