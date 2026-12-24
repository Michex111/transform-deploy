---
title: Getting started
description: Deploy your first service from GitHub in about a minute.
order: 1
---

Transform deploys a service every time you push to a branch it watches. You need a GitHub repository and no credit card.

## 1. Sign up and import a repository

1. Sign up with GitHub.
2. Choose **Create New**, then **Project**, and pick the repository.
3. Transform reads `transform.yaml` at the root of the repository and creates a project with one service for each entry.

If the repository has no `transform.yaml` yet, the import page shows a starter file you can commit. See [transform.yaml](/docs/transform-yaml).

## 2. Push

Push to the branch mapped to your production environment. Only the services whose watched folders changed are built. The rest are skipped, and the deployment list says why. See [Deployments](/docs/deployments).

## 3. Open your service

Each service gets an address as soon as its first deploy is ready. Add a custom domain from the **Domains** page; the Hobby plan includes three. See [Domains](/docs/domains).

## Use the command line

```bash
transform login --server https://deploy.example.com
transform link          # connect this checkout to its project
transform deploy        # deploy the head of the production branch
transform logs api -f   # follow the running output
```

See the [CLI reference](/docs/cli).

## What happens when nobody visits

On the Hobby plan an idle service sleeps after 15 minutes. The next request wakes it in milliseconds while the edge holds the request. Read [Sleep and wake](/docs/sleep-and-wake).
