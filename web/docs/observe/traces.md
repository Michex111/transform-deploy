---
title: Traces
description: Follow one request through your services.
order: 2
---

A trace is the path one request took: which services it touched and how long each step took.

## Read a trace

Open **Traces**, filter by service, status or duration, and choose a trace. The waterfall shows each span as a bar. A long bar is a slow step; a red bar is an error.

## Send traces

Choose **Configure Tracing** on the **Traces** page. It shows the OTLP endpoint and token for the service and the variables to set (`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_SERVICE_NAME`). Use any OpenTelemetry exporter.

## Tips

- Sort by duration to find the slowest requests.
- Choose **View logs for this trace** to see what the service wrote while it ran.
