---
title: Deployments
description: What a push does, why a service is skipped, and how to roll back.
order: 1
---

A push to a mapped branch creates a **push**. For each service Transform decides one of three things.

| Decision | When |
|---|---|
| **Skip** | The service's release is already what is running. The list says "no watched changes" |
| **Deploy without building** | A build with the same content already exists: a revert, a re-push, or a change to settings or environment values |
| **Build and deploy** | Watched files changed |

Decisions come from the **content** of the watched files, not from commit history, so force-pushes and reverts behave.

## Why it deployed

A deployment shows the files that matched, for example `services/api/server.ts` matched `services/api/**`. If the old commit is no longer in history, it says so.

## Control a push

- Put `[skip deploy]` in the commit message to skip the whole push.
- `transform deploy --force` ignores the skip decision.
- Tags, deleted branches and branches without an environment are ignored.
- A **deploy hook** is an address that deploys production when called. It is shown once. Keep it secret.

## Roll back

Open a deployment and choose **Rollback**, or run `transform rollback api` to return to the last good build.

## Failed deploys

The last deployed commit only advances when a deploy succeeds, so the next push retries automatically. Open the deployment to read the build log and the instances' last output.
