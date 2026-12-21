---
title: CDN and routing
description: Cache, redirect and rewrite at the edge.
order: 5
---

Every request to a service goes through the edge. Use the **CDN** pages of a project to see what it does and to change it.

## Pages

- **Overview**: requests, cache hit rate and bandwidth.
- **Caches**: what is cached and how long it is kept.
- **Redirects**: single redirects, and bulk import from a file.
- **Routing Rules**: rules that rewrite or respond before a request reaches your service.

## Limits

| Plan | Routing rules | Redirects |
|---|---|---|
| Hobby | 10 | None |
| Pro | 100 | 1,000 |
| Scale | 1,000 | 10,000 |

The edge also applies the plan's request rate limit (20, 200 or 2,000 requests per second). Requests over it get a 429. See [Firewall](/docs/firewall) for rules you control.
