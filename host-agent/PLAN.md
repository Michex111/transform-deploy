# Host agent: full implementation plan (for delegation to Sonnet)

## Context
`transform-deploy/host-agent` (crate `transform-agent`) is a Rust daemon on each deploy host. Today it is a skeleton: a tonic gRPC **server** (`Deployer` service in `../proto/deployer.proto`) with mTLS, config loading, and a `bollard` Docker wrapper. It builds cleanly but nothing has been exercised against Docker or a real client.

Decisions made with the user:
- **Topology flips:** the agent **dials out** to the control plane over one long-lived bidirectional gRPC stream (mTLS client), so hosts need no inbound port. The current server-side `Deployer` service is retired.
- **Full scope:** container deploys, **health checks + rollback**, **log streaming with secret redaction**, **static site deploys** (blake3 hashing, S3 upload), **host metrics reporting**.
- This plan is copied to `host-agent/PLAN.md` as the first step, so every delegated session reads it from the repo.

Existing code to reuse (do not rewrite):
- `host-agent/src/docker.rs` — `Engine` (`connect`, `deploy`, `stop`, `status`, `logs`), `DeploySpec`, `DockerError`, `split_image`. Already compiles against bollard 0.22 (note: `stop_container` returns `StopContainerResult`, options are in `bollard::query_parameters`, builders like `CreateImageOptionsBuilder`).
- `host-agent/src/config.rs` — CLI/env/TOML layering via clap + toml; extend, don't replace.
- `host-agent/build.rs` — vendored protoc + `tonic_prost_build::compile_protos`; keep.
- `host-agent/src/main.rs` — tracing setup and mTLS loading (`Identity`, `Certificate`); TLS code moves to the client side (`ClientTlsConfig`).

Environment notes for implementers: cargo is at `~/.cargo/bin` (prefix `PATH=$HOME/.cargo/bin:$PATH`); Docker is installed at `/usr/bin/docker`; the folder is **not a git repo yet**.

## Architecture

```
control plane (gRPC server, mTLS)
        ▲  Connect(stream AgentMessage) ⇄ (stream ControlMessage)
        │
  conn::Session ──► dispatch ──► deploy (docker + health + rollback)
   (reconnect,         │     ──► logs (docker logs → redact)
    heartbeat)         │     ──► static_site (fetch → hash → diff → S3)
                       │     ──► metrics (periodic, pushed unprompted)
                       ▼
                 state (on-disk JSON: last-known-good per app)
```

Module layout under `host-agent/src/`:
| File | Responsibility |
|---|---|
| `main.rs` | logging, config, build `Agent`, run session loop, SIGTERM/SIGINT shutdown |
| `config.rs` | add `control_plane_url`, `agent_id`, `state_dir`, `metrics_interval`, S3 settings, heartbeat interval; TLS paths become client cert/key + server CA |
| `conn.rs` | connect, register (`Hello`), heartbeat, exponential backoff with jitter (1s→60s), outbound `mpsc` sender shared by all tasks |
| `dispatch.rs` | match `ControlMessage` payload → spawn a task per command; keyed by `request_id`; supports `Cancel` |
| `docker.rs` | existing; add `inspect_health`, `rename`, `list_managed` (label `transform.managed=true`), `stats` |
| `deploy.rs` | deploy flow with health gate + rollback |
| `state.rs` | atomic JSON file (`write tmp + rename`) at `<state_dir>/state.json` |
| `redact.rs` | aho-corasick masker that handles matches split across chunks |
| `logs.rs` | wraps `Engine::logs` + `Redactor`, emits `LogChunk`s |
| `static_site/{mod,fetch,hash,s3}.rs` | artifact download/extract, parallel blake3, manifest diff, S3 upload |
| `metrics.rs` | host + per-container stats on an interval |
| `error.rs` | `AgentError` (thiserror) → proto `CommandError { code, message }` |

## Protocol (`proto/deployer.proto`, rewrite fully in Phase 1)
Package `deployer.v1`. Service implemented by the **control plane**:
```proto
service ControlPlane { rpc Connect(stream AgentMessage) returns (stream ControlMessage); }
```
- `ControlMessage { string request_id; oneof payload { DeployContainer, StopContainer, ContainerStatus, StreamLogs, DeployStaticSite, Cancel, Ack } }`
- `AgentMessage { string request_id; oneof payload { Hello, Heartbeat, CommandAccepted, Progress, CommandResult, CommandError, LogChunk, Metrics } }`
- `Hello { agent_id, agent_version, hostname, repeated string capabilities, repeated ManagedApp apps }` — sent first on every (re)connect so the control plane can reconcile.
- `DeployContainer { app, image, map env, repeated string secret_keys /* env keys whose values must be redacted */, repeated PortMapping ports, HealthCheck health, string registry_auth? }`
- `HealthCheck { oneof { Http{port,path,expect_status}, Tcp{port}, DockerHealth{} } ; uint32 timeout_secs; uint32 interval_secs }` — absent = "running for 5s" check.
- `DeployStaticSite { site, artifact_url, string sha256, S3Target{bucket,prefix,region,endpoint?} }`
- `StreamLogs { app, follow, tail, since_unix }`; `LogChunk { stream enum, bytes data, int64 ts_unix_nanos }`; a final `CommandResult` ends a log stream.
- `Progress { string phase; string detail }` (e.g. `pulling`, `starting`, `health_check`, `rolling_back`, `hashing`, `uploading 12/40`).
- `Metrics { host: {cpu_pct, mem_used, mem_total, disk_used, disk_total, load1}, repeated ContainerMetrics{app, cpu_pct, mem_bytes, net_rx, net_tx, restarts} }`.
Write the whole proto in Phase 1 even for features built later, so later phases touch only their own module plus one `dispatch.rs` match arm.

## Phases
Run phases **in order**; Phases 3–6 touch disjoint modules after Phase 2 and may run in parallel sessions if each only adds its own module + one dispatch arm + its config keys (merge conflicts in `dispatch.rs`/`config.rs` are small). Every phase ends with `cargo build`, `cargo clippy -- -D warnings`, `cargo test` green and a commit.

### Phase 0 — Repo hygiene
- `git init` at `transform-deploy/`, `.gitignore` (`target/`), copy this plan to `host-agent/PLAN.md`, initial commit.
- Add a `rust-toolchain.toml` (stable) and `[lints]` table; remove unused deps warnings by using or deleting them.

### Phase 1 — Protocol + dial-out connection
- Rewrite the proto as above; delete the `Deployer` server impl from `main.rs`.
- `conn.rs`: `Channel` with `ClientTlsConfig` (client identity + CA, `domain_name` from config); open `Connect`; send `Hello`; heartbeat every 15s; on stream error → backoff + reconnect; outbound `mpsc::Sender<AgentMessage>` (bounded, 1024) shared via `Agent`.
- `dispatch.rs`: per-command `tokio::spawn`, `CancellationToken` (add `tokio-util`) stored in `DashMap`/`Mutex<HashMap>` by `request_id`; reply `CommandAccepted` immediately, then `CommandResult`/`CommandError`. Unimplemented payloads → `CommandError{code: UNIMPLEMENTED}`.
- `--insecure` remains (plaintext) for dev.
- **Tests:** `tests/support/fake_cp.rs` — an in-process tonic `ControlPlane` server on an ephemeral port that records `AgentMessage`s and lets the test push `ControlMessage`s. Tests: hello on connect; heartbeat; reconnect after server restart; unknown command → error.

### Phase 2 — Container deploy, stop, status (+ state)
- Wire `DeployContainer`, `StopContainer`, `ContainerStatus` to `Engine`. Container name `transform-<app>`; labels `transform.managed=true`, `transform.app=<app>`, `transform.deploy_id=<request_id>`.
- Add `registry_auth` support on pull (`DockerCredentials`).
- `state.rs`: record per app the last successful `DeployContainer` spec (env **values for secret_keys omitted**) and container id. Populate `Hello.apps` from `list_managed` + state.
- Restart policy `unless-stopped` so containers survive agent restarts.
- **Tests:** unit (name/labels, state round-trip, atomic write); Docker integration tests gated by `#[ignore]` + `DOCKER_TESTS=1`, using `nginx:alpine` / `busybox`.

### Phase 3 — Health checks + rollback (`deploy.rs`)
Flow: pull → rename existing `transform-<app>` to `transform-<app>-prev` and stop it → create+start new → health gate → on pass remove `-prev` and update state → on fail/timeout: stop+remove new, rename `-prev` back, start it, return `CommandError{code: HEALTH_CHECK_FAILED}` with last 50 log lines. Emit `Progress` at each step. Port conflicts mean old must be stopped before new starts (accept brief downtime; note it in code comment).
- Http check via `reqwest` (rustls, no default features) against `127.0.0.1:<host_port>`; Tcp via `TcpStream::connect`; DockerHealth via inspect `State.Health.Status`.
- Serialize deploys per app (`HashMap<app, Mutex<()>>`); concurrent deploy of the same app waits.
- Cancel during deploy → roll back.
- **Tests:** healthy deploy; failing HTTP path → rollback restores previous container; first-ever deploy failure → nothing left running.

### Phase 4 — Log streaming + redaction (`logs.rs`, `redact.rs`)
- Enable `aho-corasick` and `bytes`.
- `Redactor::new(secrets)` built from the app's current secret values (kept **in memory only**, from the last `DeployContainer` in this process; if the agent restarted, read them from the running container's env via inspect). Ignore secrets shorter than 6 bytes.
- Streaming correctness: keep a carry-over tail of `max_secret_len - 1` bytes between chunks so a secret split across chunks is still masked; replace with `****`.
- Batch: flush `LogChunk` every 64 KiB or 200 ms. Cancel stops the docker stream.
- **Tests:** unit tests for redaction across chunk boundaries, overlapping secrets, no-secret fast path; property test optional (`proptest`).

### Phase 5 — Static site deploys (`static_site/`)
- Enable `blake3`, `rayon`, `aws-sdk-s3` + `aws-config` (credentials from env/instance profile; optional `endpoint` for MinIO/R2 with path-style), `reqwest`, `tar` + `flate2`, `walkdir`, `mime_guess`, `tempfile`, `serde_json`.
- Flow: download `artifact_url` (tar.gz) to tempdir, verify `sha256` → extract (reject `..`/absolute paths and symlinks) → hash all files with blake3 via rayon inside `spawn_blocking` → fetch `<prefix>/.transform-manifest.json` (path → hash) → upload changed/new files (concurrency 16, `Content-Type` from `mime_guess`, `Cache-Control` immutable for hashed asset names, `no-cache` for `*.html`) → upload new manifest **last** → delete removed files. `Progress` every 10 files.
- **Tests:** unit for hash/diff/path sanitizing; integration with MinIO container gated by `S3_TESTS=1`.

### Phase 6 — Host metrics (`metrics.rs`)
- Add `sysinfo` for host CPU/mem/disk/load; per-container via bollard `stats` (one-shot, `stream=false`) for managed containers.
- Push `Metrics` every `metrics_interval` (default 30s) while connected; never blocks the command path (drop if outbound channel full).
- **Tests:** unit for CPU% calculation from docker stats deltas.

### Phase 7 — Packaging + ops
- `deploy/transform-agent.service` (systemd: `Restart=always`, runs as user in `docker` group, `EnvironmentFile=/etc/transform-agent/env`), example `/etc/transform-agent/config.toml`.
- `scripts/gen-dev-certs.sh` (openssl: CA, server cert for fake CP, client cert for agent).
- `README.md`: config reference, dev run with fake control plane, test flags.
- Release profile: `lto = "thin"`, `strip = true`.

## Delegation notes for Sonnet sessions
- One session per phase; brief = "Implement Phase N of `host-agent/PLAN.md`". Each session reads PLAN.md and the current source first, keeps existing APIs, and stops to ask if the proto must change beyond what PLAN.md specifies.
- Check crate APIs against the versions in `Cargo.lock` (bollard 0.22 and tonic 0.14 APIs differ from older docs); verify by compiling, not from memory.
- No secrets in logs or state files; `tracing` fields for env must use keys only.

## Verification (end to end)
1. `cargo build && cargo clippy -- -D warnings && cargo test` (unit + fake control plane).
2. `DOCKER_TESTS=1 cargo test -- --ignored` (deploy, rollback, logs against real Docker).
3. `S3_TESTS=1 cargo test -- --ignored static_site` with `docker run minio/minio`.
4. Manual: `scripts/gen-dev-certs.sh`; run the fake control plane example binary (`cargo run --example fake_cp`) which sends a scripted `DeployContainer` (nginx with a bad health path, then a good one), `StreamLogs` with a secret env value echoed by `busybox`, and `DeployStaticSite`; confirm `Progress`, rollback, `****` redaction, MinIO objects, and `Metrics` messages in its output.
5. Kill and restart the agent mid-session: it reconnects with backoff and its `Hello.apps` lists the running containers.
