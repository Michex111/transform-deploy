---
title: Teams and billing
description: Roles, plans, spend limits, tokens and webhooks.
order: 1
---

## Roles

| Role | Can |
|---|---|
| **Viewer** | Read everything except secrets. Viewers are free |
| **Developer** | Deploy, change settings and environment values, create tokens |
| **Admin** | Manage members, billing, firewall and protection |
| **Owner** | Everything, including deleting the team |

## Plans

Pro is priced per team, not per seat. Change plan from **Settings**, then **Billing**. Upgrading opens a hosted checkout; Transform never asks for card details in the dashboard. See [Limits](/docs/limits) for what each plan includes.

## Spend limit

Under **Spend Management** set a monthly limit, choose alert thresholds (50, 75 and 100 percent) and decide whether to pause projects when the limit is reached. The limit is on by default so a bill never surprises you.

## Invoices

**Invoices** lists every invoice with a download link for the PDF.

## Webhooks

**Webhooks** sends events (such as `deploy.failed` or `service.woke`) to your address. The signing secret is shown once. Choose **Send test** to check an endpoint, and read the last deliveries to debug it.

## Personal access tokens

Under **Account**, then **Tokens**, create a token for the CLI or the API. Choose a scope (your whole account or one team) and an expiry. The token is shown once.

## Notifications

**My Notifications** chooses, per event, whether you hear about it in the dashboard, by email or both.
