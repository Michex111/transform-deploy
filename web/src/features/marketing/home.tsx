import { MotionConfig } from "motion/react";
import "./home.css";
import { Hero } from "./hero";
import { usePageMeta } from "./motion";
import { ClosingCta, Everything, PricingTeaser, ProofFree, ProofMonorepo, ProofSleep } from "./sections";
import { RecentlyShipped } from "./shipped";

export function HomePage() {
  usePageMeta("Transform", "Deploy apps, APIs and portfolio projects for free. Services sleep when idle and wake in milliseconds.");
  return (
    <MotionConfig reducedMotion="user">
      <Hero />
      <ProofSleep />
      <ProofMonorepo />
      <ProofFree />
      <RecentlyShipped />
      <Everything />
      <PricingTeaser />
      <ClosingCta />
    </MotionConfig>
  );
}
