import type { ComponentType } from "react";
import { CdnCaches, CdnPurgeHistory } from "./caches";
import { CdnOverview } from "./overview";
import { CdnRedirects } from "./redirects";
import { CdnRouteEditor } from "./route-editor";
import { CdnRouting, CdnRoutingHistory } from "./routing";

/** The built pages of the CDN panel, by panel row (`""` is the overview). */
export const CDN_PAGES: Record<string, ComponentType> = {
  "": CdnOverview,
  caches: CdnCaches,
  redirects: CdnRedirects,
  routing: CdnRouting,
};
/** Pages that are not panel rows but live under one (they keep the panel and its row lit). */
export const CDN_SUBPAGES: { path: string; crumb: string[]; component: ComponentType }[] = [
  { path: "caches/history", crumb: ["CDN", "Caches", "History"], component: CdnPurgeHistory },
  { path: "routing/history", crumb: ["CDN", "Routing Rules", "History"], component: CdnRoutingHistory },
  { path: "routing/new", crumb: ["CDN", "Routing Rules", "New Rule"], component: CdnRouteEditor },
  { path: "routing/$rid", crumb: ["CDN", "Routing Rules", "Edit Rule"], component: CdnRouteEditor },
];
