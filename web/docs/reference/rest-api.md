---
title: REST API
description: Conventions for the API the dashboard and CLI both use.
order: 1
---

Everything the dashboard does goes through the REST API under `/api/v1`. The OpenAPI document in the repository (`control-plane/api/openapi.yaml`) is the source of truth, and `control-plane/api/API_REFERENCE.md` lists every endpoint with its role, plan gate, request, response and an example.

## Authenticate

Send a personal access token as a bearer token:

```bash
curl -H "Authorization: Bearer $TRANSFORM_TOKEN" https://deploy.example.com/api/v1/me
```

Create tokens under **Account**, then **Tokens**.

## Errors

Errors are JSON problem documents with a status, a short title and a detail line. The status codes you will see are 400 (bad input), 401 (not signed in), 403 (your role cannot do this), 404, 409 (a conflict, such as a limit) and 422 (validation).

## Roles and plans

Each endpoint lists the lowest role that can call it, and the plan limit it depends on. A call that needs a higher plan returns 402 `plan_required` with the plan that has it and the name of the limit; a role too low returns 403 `insufficient_role`.

## Areas

Organizations and members, projects and services, deployments, environment variables, domains, observability, traces, firewall, CDN, web analytics, Speed Insights, storage, sandboxes, drives and daemons, notifications, billing, webhooks and account.

The control plane serves every endpoint of the contract, and each declares the least role that may call it (`x-min-role`: an organization's `viewer`, `developer`, `admin` or `owner`; `user` for anyone signed in; `platform_admin`).
