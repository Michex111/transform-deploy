import { feature as deploys } from "./deploys";
import { feature as events } from "./events";
import { validateFeatures, type Feature } from "./registry";

/**
 * Every page of a service. A new one is one line here (plus its folder); the navigation, the
 * routes and the plan gate are all built from this list.
 */
export const features: readonly Feature[] = [deploys, events];

validateFeatures(features);
