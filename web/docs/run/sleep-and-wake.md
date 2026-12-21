---
title: Sleep and wake
description: Idle services sleep, and wake on the next request in milliseconds.
order: 1
---

A service that gets no traffic for a while goes to sleep. It stops using compute, so a free plan can afford it. The next request wakes it.

## How a wake works

1. A request reaches the edge for a sleeping service.
2. The edge **holds the request** and asks the host to resume the service.
3. The service answers. Nothing is dropped.

You can see every wake in [Observability](/docs/observability): the **Wake time** chart shows p50 and p95, and **Wakes** counts them.

## Settings

Open a service, then **Settings**, then **Runtime**, and find **Sleep when idle**.

| Plan | Behaviour |
|---|---|
| Hobby | Sleeps after 15 minutes. Fixed |
| Pro and Scale | Sleep is on by default. Choose 5, 10, 15, 30 or 60 minutes, or turn it off to keep the service **always on** |

The same settings can live in `transform.yaml` or as an override: `run.sleep.enabled` and `run.sleep.after`.

## Wake now

A sleeping service shows a **Sleeping** status. Developers can choose **Wake now** on the Compute page to wake it by hand.

## When to keep a service awake

- A service that holds an open connection, such as a worker that polls.
- A service where the first visitor must never see even a short pause.

Always-on is the main reason to move to Pro. Everything else about sleep is the same on every plan.
