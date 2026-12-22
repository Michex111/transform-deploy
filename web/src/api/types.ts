import type { components } from "./schema";

type S = components["schemas"];
export type Me = S["Me"];
export type Org = S["Org"];
export type Project = S["Project"];
export type ProjectDetail = S["ProjectDetail"];
export type ServiceEnv = S["ServiceEnv"];
export type Deployment = S["Deployment"];
export type DeploymentDetail = S["DeploymentDetail"];
export type Build = S["Build"];
export type MetricsResult = S["MetricsResult"];
export type MetricSeries = S["MetricSeries"];
export type Role = S["Role"];
export type Member = S["Member"];
export type GitHubInstallation = S["GitHubInstallation"];
export type GitHubInstallationList = S["GitHubInstallationList"];
export type GitHubRepo = S["GitHubRepo"];
export type GitHubRepoConfig = S["GitHubRepoConfig"];
export type ImportedProject = S["ImportedProject"];
export type Plan = S["Plan"];
export type PlanState = S["PlanState"];
export type ApiEvent = S["Event"];
export type EventKind = S["EventKind"];
export type AuditEntry = S["AuditEntry"];
export type Domain = S["Domain"];

/** One build log line as the control plane streams it. */
export interface BuildLogLine {
  seq: number;
  at: string;
  stream: string;
  line: string;
}
/** One runtime log line (NDJSON); the last line of a page can be a trailer with `done`. */
export interface RuntimeLogLine {
  id?: number;
  ts?: string;
  stream?: string;
  instance?: number;
  data?: string;
  done?: boolean;
  next?: string;
}
export type EnvState = S["EnvState"];
export type EnvVar = S["EnvVar"];
export type DeployProjectRequest = S["DeployProjectRequest"];
export type DeployProjectResponse = S["DeployProjectResponse"];
export type Environment = S["Environment"];
export type DeployHook = S["DeployHook"];
export type CreatedDeployHook = S["CreatedDeployHook"];
export type InstancesState = S["InstancesState"];
export type ServiceInstance = S["ServiceInstance"];
export type DiskState = S["DiskState"];
export type ConnectInfo = S["ConnectInfo"];
export type ShellTicket = S["ShellTicket"];
export type ServiceSettings = S["ServiceSettings"];
export type SettingValue = S["SettingValue"];
export type Push = S["Push"];
export type Decision = S["Decision"];
export type DeploymentTarget = S["DeploymentTarget"];

// Account, billing and team settings (phase 25)
export type PersonalToken = S["PersonalToken"];
export type Invite = S["Invite"];
export type Identity = S["Identity"];
export type IdentityProvider = Identity["provider"];
export type NotificationPrefs = S["NotificationPrefs"]["prefs"];
export type NotificationKind = keyof NotificationPrefs;
export type Billing = S["Billing"];
export type CatalogPlan = S["CatalogPlan"];
export type PaymentMethod = S["PaymentMethod"];
export type SpendSettings = S["SpendSettings"];
export type Invoice = S["Invoice"];
export type Webhook = S["Webhook"];
export type WebhookDelivery = S["WebhookDelivery"];
export type WebhookEventKind = S["WebhookEventKind"];
export type Protection = S["Protection"];
export type ProjectProtection = S["ProjectProtection"];
export type SharedEnvVar = S["SharedEnvVar"];
export type SharedEnvList = S["SharedEnvList"];
export type EnvWarningList = S["EnvWarningList"];
export type UsageHistory = S["UsageHistory"];
export type Security = S["Security"];
export type TeamToken = S["TeamToken"];
export type LogDrain = S["LogDrain"];
export type CreatedLogDrain = S["CreatedLogDrain"];
