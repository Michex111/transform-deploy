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
