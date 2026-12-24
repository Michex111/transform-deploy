import { lazyRouteComponent } from "@tanstack/react-router";

// The log and trace filters are sizeable, so they arrive with the pages that use them (see `withPanel` in router.tsx).
// `lazyRouteComponent` renders at once when already loaded, so the panel does not flash in after its page.
export const LogsPanel = lazyRouteComponent(() => import("./logs-panel"), "LogsPanel");
export const TracesPanel = lazyRouteComponent(() => import("./traces-panel"), "TracesPanel");
