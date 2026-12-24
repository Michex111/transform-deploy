---
title: Domains
description: Put a service on your own address.
order: 2
---

Every service has a generated address. Add your own from the **Domains** page of the service, or with the CLI.

```bash
transform domains add api app.example.com   # prints the DNS records to create
transform domains verify api app.example.com
```

## DNS records

Create the records the page shows, then choose **Verify**. Until the records resolve, the domain shows as pending and the generated address keeps working. TLS certificates are issued after verification.

## Limits

| Plan | Custom domains |
|---|---|
| Hobby | 3 |
| Pro | 25 |
| Scale | 200 |

Redirects and routing rules at the edge are covered in [CDN](/docs/cdn).
