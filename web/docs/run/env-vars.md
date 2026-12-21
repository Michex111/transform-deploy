---
title: Environment variables
description: Set values per environment, keep secrets out of your repository.
order: 3
---

Values live in the dashboard, scoped to an environment such as production or preview. The repository only names the secrets a service needs (`run.secrets` in [transform.yaml](/docs/transform-yaml)).

## In the dashboard

Open a service, then **Environment Variables**. Add a name and value, or paste a whole `.env` file into the name field to add many at once. Mark a variable **Secret** to hide its value after saving.

## From the command line

```bash
transform env list api
transform env set api LOG_LEVEL=debug
transform env set api DATABASE_URL --secret   # the value is read from standard input
transform env import api .env                 # shows the change, then applies it as one change
```

`--dry-run` shows an import without applying it, `--prune` removes variables that are not in the file, and `--secret KEY` marks a key as secret.

## Good to know

- Changing a value redeploys the service without building again.
- Secret values are never returned by the API, in the dashboard or in logs.
