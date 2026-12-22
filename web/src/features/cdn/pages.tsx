import { lazyRouteComponent } from "@tanstack/react-router";
import type { ComponentType } from "react";

const CdnCaches = lazyRouteComponent(() => import("./caches"), "CdnCaches");
const CdnPurgeHistory = lazyRouteComponent(() => import("./caches"), "CdnPurgeHistory");
const CdnOverview = lazyRouteComponent(() => import("./overview"), "CdnOverview");
const CdnRedirects = lazyRouteComponent(() => import("./redirects"), "CdnRedirects");
const CdnRouteEditor = lazyRouteComponent(() => import("./route-editor"), "CdnRouteEditor");
const CdnRouting = lazyRouteComponent(() => import("./routing"), "CdnRouting");
const CdnRoutingHistory = lazyRouteComponent(() => import("./routing"), "CdnRoutingHistory");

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
