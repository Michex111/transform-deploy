---
title: Sandboxes
description: Short-lived, isolated runtimes for code you do not trust, such as agents.
order: 7
---

A sandbox is an isolated environment you create on demand. It has a shell, optional environment variables, a timeout and, if you want one, a snapshot to start from.

## Create one

Open **Sandboxes**, choose **Create Sandbox**, pick a timeout and add any environment variables. Paste a `.env` file into a variable name to add several at once. Values marked **Secret** are write-only.

## Run things

- The **Shell** tab is a terminal; **Logs** shows output and **Ports** lists what the sandbox exposes.
- The **Environment** tab edits variables for new shells.
- **Extend** adds 15 minutes or an hour, up to the plan's maximum.
- **Copy Prompt for Agent** copies instructions that tell an AI agent how to use this sandbox: its name, how to run commands, and which variables exist (names only).

## Limits

| Plan | Running at once | Longest run |
|---|---|---|
| Hobby | 1 | 60 minutes |
| Pro | 10 | 300 minutes |
| Scale | 50 | 300 minutes |

When the timeout passes the sandbox stops. Its snapshots are kept until you delete them.
