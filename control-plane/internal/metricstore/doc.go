// Package metricstore keeps what services use (CPU, memory, network) and what they serve (requests, status
// classes, latency), at three resolutions: what was measured, a point a minute for a week, a point an hour for as long
// as the plan keeps metrics.
//
// Resource samples arrive from the agent gateway; request counts from the edge router through the control
// plane's ingest endpoint. Both are read as named series (see Catalog) over a time range, so adding a metric is adding a
// name here and nowhere else in the read path.
package metricstore
