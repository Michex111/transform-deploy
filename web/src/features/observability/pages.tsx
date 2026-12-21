import type { ComponentType } from "react";
import { SandboxObservabilityPage } from "@/features/sandboxes/observability";
import { BlobObservabilityPage } from "@/features/storage/blob-observability";
import { AlertsPage } from "./alerts";
import { NotebooksPage } from "./notebooks";
import { QueryPage } from "./query";
import { BuildsPage, CachingPage, DataTransferPage, EdgeRequestsPage, InstancesPage, ObservabilityOverview, ServicesPage } from "./resources";

/** The built pages of the Observability panel, by panel row (`""` is the overview). Rows missing here still show the placeholder. */
export const OBSERVABILITY_PAGES: Record<string, ComponentType> = {
  "": ObservabilityOverview,
  query: QueryPage,
  notebooks: NotebooksPage,
  alerts: AlertsPage,
  services: ServicesPage,
  instances: InstancesPage,
  "edge-requests": EdgeRequestsPage,
  caching: CachingPage,
  "data-transfer": DataTransferPage,
  builds: BuildsPage,
  blob: BlobObservabilityPage,
  sandboxes: SandboxObservabilityPage,
};
