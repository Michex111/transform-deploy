---
title: transform.yaml
description: Describe your services, what they watch, and how they run.
order: 2
---

`transform.yaml` lives in your repository and is read at the commit you push. Secrets and environment values are never in this file; they live in the dashboard.

```yaml
version: 1
services:
  api:
    type: container
    watch:
      - services/api/**
      - packages/shared/**
      - "!**/*.md"
    build:
      context: .
      dockerfile: services/api/Dockerfile
      target: prod
      args: { NODE_ENV: production }
    run:
      port: 8000
      health: { http: /healthz, timeout: 60s }
      resources: { cpu: 0.5, memory: 512Mi }
      secrets: [DATABASE_URL]
  web:
    type: static
    watch: [apps/web/**, packages/ui/**]
    build:
      image: node:22
      command: pnpm i --frozen-lockfile && pnpm --filter web build
      output: apps/web/dist
```

## Services

| Field | Meaning |
|---|---|
| `type` | `container` or `static` |
| `watch` | Which files make this service rebuild. Gitignore-style patterns; `!` excludes; the last match wins |
| `build` | How to build it: a Dockerfile, or an image and a command for static sites |
| `run.port` | The container port. The platform picks the host port |
| `run.health` | The health check and how long to wait for it |
| `run.resources` | CPU and memory |
| `run.secrets` | Names only. Set the values in the dashboard |

## Rules

- The Dockerfile and `.dockerignore` are always inputs.
- If `watch` is omitted, it defaults to the build context. The validator warns when that is the repository root.
- Editing `transform.yaml` only affects the services whose own sections changed. Comments do not count.
- A service removed from the file is marked **orphaned**. It is never deleted for you.
- A missing or invalid file fails the GitHub check with line-numbered errors, and nothing deploys.

Check a file before you push:

```bash
transform why --base <deployed-sha>   # offline: what a push would build, and why
```
