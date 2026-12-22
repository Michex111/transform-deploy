import { paths } from "./paths";

const AREAS: Record<string, string> = { Observability: "observability", Firewall: "firewall", CDN: "cdn", Storage: "stores", Sandboxes: "sandboxes" };
const SUBS: Record<string, string> = { Instances: "instances", Services: "services", Notebooks: "notebooks", Caches: "caches", "Routing Rules": "routing" };

/** Where each word of a breadcrumb leads, or undefined for a word that names no page of its own. */
export function crumbHrefs(crumb: string[], at: { org: string; projectId?: string; se?: string }): (string | undefined)[] {
  const area = AREAS[crumb[0] ?? ""];
  if (!area) return crumb.map(() => undefined);
  // Storage and sandboxes belong to the team; the rest follow the service in the URL.
  const inService = area !== "stores" && area !== "sandboxes" && at.projectId && at.se;
  const href = (sub?: string) => (inService ? paths.serviceArea(at.org, at.projectId!, at.se!, area, sub) : paths.orgArea(at.org, area, sub));
  return crumb.map((c, i) => (i === 0 ? href() : SUBS[c] ? href(SUBS[c]) : undefined));
}
