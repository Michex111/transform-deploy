import type { components } from "./schema";

/** Every schema in api/openapi.yaml. Regenerate with `npm run gen:api`. */
export type Schemas = components["schemas"];

export type Me = Schemas["Me"];
export type Org = Schemas["Org"];
export type OrgMembership = Schemas["OrgMembership"];
export type Project = Schemas["Project"];
export type ProjectDetail = Schemas["ProjectDetail"];
export type Push = Schemas["Push"];
export type Decision = Schemas["Decision"];
export type ServiceEnv = Schemas["ServiceEnv"];
export type Deployment = Schemas["Deployment"];
export type Host = Schemas["Host"];
export type PlanState = Schemas["PlanState"];
export type PlanLimits = Schemas["PlanLimits"];
export type TimelineEvent = Schemas["Event"];
export type EventKind = Schemas["EventKind"];
export type GitHubInstallation = Schemas["GitHubInstallation"];
export type GitHubRepo = Schemas["GitHubRepo"];

/** A feature flag a plan can switch on. The names are the server's (internal/entitlements). */
export type PlanFeature = "shell" | "disk";
