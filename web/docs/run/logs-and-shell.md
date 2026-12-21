---
title: Logs and shell
description: Search what a service wrote, and open a shell inside it.
order: 4
---

## Runtime logs

Open a service, then **Logs**. Filter by text, level, stream (stdout or stderr), instance, deployment and time range. Choose a bar in the histogram to zoom in.

```bash
transform logs api -f                                         # follow
transform logs api --since 2h --grep timeout --stream stderr  # search history
transform logs api --deploy <deployment-id>                   # what one release wrote
transform logs api --build                                    # the latest build
```

Logs are kept for 3 days on Hobby, 14 on Pro and 30 on Scale.

## Shell

Pro and Scale can open a shell in a running service from the **Shell** page or the CLI.

```bash
transform shell api                  # an interactive shell
transform shell api -- ls -l /app    # one command, with its output and exit status
```

Type `~.` at the start of a line to disconnect. Opening and closing a shell is recorded in the audit log.

[Sandboxes](/docs/sandboxes) have a shell on every plan.
