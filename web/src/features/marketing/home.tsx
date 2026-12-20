import { Hero } from "./hero";
import { usePageMeta } from "./motion";
import { ClosingCta, Everything, Marquee, PricingTeaser, ProofFree, ProofMonorepo, ProofSleep } from "./sections";

export function HomePage() {
  usePageMeta("Transform", "Deploy apps, APIs and portfolio projects for free. Services sleep when idle and wake in milliseconds.");
  return (
    <>
      <Hero />
      <Marquee />
      <ProofSleep />
      <ProofMonorepo />
      <ProofFree />
      <Everything />
      <PricingTeaser />
      <ClosingCta />
    </>
  );
}
