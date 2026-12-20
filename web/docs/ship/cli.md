---
title: CLI
description: Everything you can do from a terminal.
order: 2
---

```bash
transform login --server https://deploy.example.com
transform whoami
```

For CI, set `TRANSFORM_TOKEN` (an access token from **Account**, then **Tokens**) and `TRANSFORM_SERVER`. Nothing is written to disk then.

## In a repository

| Command | What it does |
|---|---|
| `transform link` | Connect this checkout to its project |
| `transform status` | Every service: latest deployment, commit and URL |
| `transform deploy [service]` | Deploy the head of the production branch. `--env`, `--force`, `--sha` |
| `transform deploys api` | Recent deployments |
| `transform rollback api` | Back to the last good build |
| `transform logs api -f` | Follow running output. `--build`, `--since`, `--grep` |
| `transform shell api` | A shell in the running service (Pro and Scale) |
| `transform instances api` | The copies of a service and their state |
| `transform scale api 3` | Run three copies |
| `transform disk api` | The persistent disk |
| `transform metrics api` | CPU, memory, network, requests and latency |
| `transform env set api KEY=value` | Environment variables |
| `transform domains add api app.example.com` | Add a domain and print its DNS records |
| `transform events` | What happened to your services |
| `transform settings api` | Each setting and where its value comes from |
| `transform plan` | What your plan includes |

Run any command with `--help` for its options.
