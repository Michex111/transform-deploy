---
title: Observability
description: Logs, metrics, queries, notebooks and alerts.
order: 1
---

**Observability** has one place for everything a service reports.

| Page | What it shows |
|---|---|
| **Overview** | The health of the project at a glance |
| **Query** | Ask a question of your metrics and save the result |
| **Notebooks** | Saved queries and charts that you can share (Pro and Scale) |
| **Alerts** | Notify when a query crosses a threshold (Pro and Scale) |
| **Services, Instances, Disks, Sandboxes** | Compute: CPU, memory, restarts, **wake time** and disk use |
| **Edge Requests, Caching, Data Transfer** | What the edge served |
| **Builds** | Build time and outcomes |
| **Blob** | Storage operations and size |

## Wake time

The **Services** page charts how long sleeping services took to wake (p50 and p95, in milliseconds) and counts wakes. See [Sleep and wake](/docs/sleep-and-wake).

## Alerts

An alert watches a query. When it fires, you get a notification in the dashboard and, if you have turned it on, by email. Webhooks can also carry `alert.fired` and `alert.resolved` events to your own systems. See [Teams and billing](/docs/teams-and-billing).

## Retention

Metrics are kept 3 days on Hobby, 30 on Pro and 90 on Scale. Logs are kept 3, 14 and 30 days.
