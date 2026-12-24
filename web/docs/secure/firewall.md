---
title: Firewall
description: Rules, rate limits, IP blocks and bypasses at the edge.
order: 1
---

The firewall runs before a request reaches your service.

## Pages

| Page | What it does |
|---|---|
| **Overview** | Traffic, denied requests and the alerts that watch this service |
| **Rules** | Match requests, then log, deny, challenge, rate-limit or bypass them |
| **Traffic** | Every request by IP, user agent, path, host, network, country and rule |
| **Audit Log** | Who changed which rule, and when |
| **Bot Management** | Settings for automated traffic |
| **Persistent Actions** | Blocks that stay after a rule changes |

## Rules

Build a rule from conditions (path, method, header, IP, country and more), choose an action, and save. Changes are **staged**: review them, then publish, or discard them all.

## Filter the traffic

On **Traffic**, choose **Add Filter** and pick a dimension and value. Filters appear as pills, narrow every chart and list, and stay in the address so you can share the view. Use **Filter by this value** on any row to add one quickly.

## Limits

| Plan | Rules | Rate limits | IP blocks | Bypasses |
|---|---|---|---|---|
| Hobby | 3 | 1 | 10 | 0 |
| Pro | 40 | 5 | 100 | 10 |
| Scale | 100 | 20 | 500 | 50 |
