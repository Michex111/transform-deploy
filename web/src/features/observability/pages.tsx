import { lazyRouteComponent } from "@tanstack/react-router";
import type { ComponentType } from "react";

const SandboxObservabilityPage = lazyRouteComponent(() => import("@/features/sandboxes/observability"), "SandboxObservabilityPage");
const BlobObservabilityPage = lazyRouteComponent(() => import("@/features/storage/blob-observability"), "BlobObservabilityPage");
const AlertsPage = lazyRouteComponent(() => import("./alerts"), "AlertsPage");
const NotebooksPage = lazyRouteComponent(() => import("./notebooks"), "NotebooksPage");
const QueryPage = lazyRouteComponent(() => import("./query"), "QueryPage");
const BuildsPage = lazyRouteComponent(() => import("./resources"), "BuildsPage");
const CachingPage = lazyRouteComponent(() => import("./resources"), "CachingPage");
const DataTransferPage = lazyRouteComponent(() => import("./resources"), "DataTransferPage");
const DisksPage = lazyRouteComponent(() => import("./disks"), "DisksPage");
const EdgeRequestsPage = lazyRouteComponent(() => import("./resources"), "EdgeRequestsPage");
const InstancesPage = lazyRouteComponent(() => import("./resources"), "InstancesPage");
const ObservabilityOverview = lazyRouteComponent(() => import("./resources"), "ObservabilityOverview");
const ServicesPage = lazyRouteComponent(() => import("./resources"), "ServicesPage");

/** The built pages of the Observability panel, by panel row (`""` is the overview). Rows missing here still show the placeholder. */
export const OBSERVABILITY_PAGES: Record<string, ComponentType> = {
  "": ObservabilityOverview,
  query: QueryPage,
  notebooks: NotebooksPage,
  alerts: AlertsPage,
  services: ServicesPage,
  instances: InstancesPage,
  disks: DisksPage,
  "edge-requests": EdgeRequestsPage,
  caching: CachingPage,
  "data-transfer": DataTransferPage,
  builds: BuildsPage,
  blob: BlobObservabilityPage,
  sandboxes: SandboxObservabilityPage,
};
