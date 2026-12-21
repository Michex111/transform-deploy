# transform-agent

The agent that runs on each deploy host. It **dials out** to the control plane over one long-lived,
mutually authenticated gRPC stream, so hosts need no open inbound port. Over that stream the control
plane tells it to run containers, stream their logs, and publish static sites to S3, and the agent
reports back what happened plus host and container metrics.

```
control plane (gRPC server, mTLS)
        ^  ControlPlane.Session(stream AgentMessage) <-> (stream ControlMessage)
        |
   conn.rs (reconnect, heartbeat) -> dispatch.rs -> deploy.rs   containers: health gate + rollback
                                                  -> logs.rs     log streaming through redact.rs
                                                  -> static_site/ download, hash, diff, sync to S3
                                     metrics.rs   pushed on an interval
                                     state.rs     last good deploy per app (JSON, no secret values)
```

The protocol is defined in [`../proto/deployer.proto`](../proto/deployer.proto). The agent is the client;
the control plane implements `ControlPlane.Session`.

## Quick start (development)

```bash
cargo build
scripts/gen-dev-certs.sh dev-certs            # private CA, a server cert and an agent cert
```

In one terminal, a small interactive control plane:

```bash
cargo run --example fake_cp -- --tls-cert dev-certs/server.pem --tls-key dev-certs/server.key --tls-client-ca dev-certs/ca.pem
```

In another, the agent:

```bash
cargo run -- --control-plane-url https://127.0.0.1:7443 --tls-domain localhost \
  --tls-cert dev-certs/agent.pem --tls-key dev-certs/agent.key --tls-ca dev-certs/ca.pem \
  --state-dir /tmp/transform-agent-state
```

Then type commands into the first terminal:

```
deploy web nginx:alpine 8080:80 http:/      deploy with a port map and an HTTP health check
status web
logs web follow
stop web rm
help
```

For a quick run without certificates use `--insecure` on both sides. Never do that anywhere real.

## Configuration

Each setting can be a flag, an `AGENT_*` environment variable, or a key in the TOML file given with
`--config`. Precedence is flag, then environment, then file. Unknown keys in the file are an error.
A full commented example is in [`deploy/config.example.toml`](deploy/config.example.toml).

| Flag | Environment | TOML key | Default |
|---|---|---|---|
| `--config` | `AGENT_CONFIG` | | none |
| `--control-plane-url` | `AGENT_CONTROL_PLANE_URL` | `control_plane_url` | **required** |
| `--agent-id` | `AGENT_ID` | `agent_id` | hostname |
| `--tls-cert` | `AGENT_TLS_CERT` | `tls_cert` | required unless `--insecure` |
| `--tls-key` | `AGENT_TLS_KEY` | `tls_key` | required unless `--insecure` |
| `--tls-ca` | `AGENT_TLS_CA` | `tls_ca` | required unless `--insecure` |
| `--tls-domain` | `AGENT_TLS_DOMAIN` | `tls_domain` | host of the URL |
| `--insecure` | `AGENT_INSECURE` | | off; development only |
| `--docker-socket` | `AGENT_DOCKER_SOCKET` | `docker_socket` | platform default |
| `--state-dir` | `AGENT_STATE_DIR` | `state_dir` | `/var/lib/transform-agent` |
| `--heartbeat-secs` | `AGENT_HEARTBEAT_SECS` | `heartbeat_secs` | 15 |
| `--metrics-interval-secs` | `AGENT_METRICS_INTERVAL_SECS` | `metrics_interval_secs` | 30 (0 = off) |
| `--exec` | `AGENT_EXEC` | `exec` | on; `--exec=false` stops the agent offering shells (the `exec` capability) |
| `--exec-idle-secs` | `AGENT_EXEC_IDLE_SECS` | `exec_idle_secs` | 1800: a shell with no input and no output for this long is ended |
| `--exec-max-secs` | `AGENT_EXEC_MAX_SECS` | `exec_max_secs` | 7200: a shell is ended after this long whatever it is doing |
| `--sandboxes` | `AGENT_SANDBOXES` | `sandboxes` | on; `--sandboxes=false` stops the agent offering sandboxes and snapshots (the `sandbox` and `snapshot` capabilities) |
| `--sandbox-runtime` | `AGENT_SANDBOX_RUNTIME` | `sandbox_runtime` | unset: the OCI runtime sandbox containers use (for example gVisor's `runsc`, registered with Docker) |
| `--private-ip` | `AGENT_PRIVATE_IP` | `private_ip` | this machine's address, if it is a private one (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7) |
| `--labels` | `AGENT_LABELS` | `labels` (a table) | none; `key=value,key=value` |

**Sleep and wake.** The agent always offers the capability `sleep`: `SleepContainer` pauses a managed container (frozen
with its memory and port, so waking is a resume, not a cold start) and `WakeContainer` resumes it and reports how long that
took (`WakeResult.wake_ms`, 0 when it was not asleep). The control plane decides when a service is idle.

**Sandboxes.** An app named `x-` and 32 hex digits is a sandbox: its container drops every capability but `CHOWN`,
`DAC_OVERRIDE`, `FOWNER`, `FSETID`, `KILL`, `SETGID`, `SETUID` and `NET_BIND_SERVICE`, runs an init, and uses
`AGENT_SANDBOX_RUNTIME` when set. `ExecStart` takes variables and a directory for one command (capability `exec_env`).
`SnapshotContainer` (capability `snapshot`) commits a sandbox's container, pushes it to the image given with the
credentials given, answers its size and digest, and removes the local copy; it refuses an app that is not a sandbox.

**Persistent disks.** The agent always offers the capability `volumes`: a container may mount Docker named volumes `transform-vol-<id>` (labelled as managed, made before the old container is stopped, mounted again by every later container). A deploy never removes one; only the control plane's `RemoveVolume` does, and the agent refuses it for a volume that is not its own or that a container still mounts. Usage is measured and reported with the metrics; the size is a soft limit the control plane warns about, not one the agent enforces.

**Shells.** `ExecStart` runs a command inside a running container this agent manages (never any other container), with
its input and output streamed through the control plane: with a terminal (`tty`) or without, resizes, and the command's
exit status. It runs as the container's own user with the container's limits and restrictions (no extra privileges).
At most 4 shells are open per app, output is held to about 1 MiB a second, and Cancel (or the session ending) kills the
command. What passes through is not stored, logged or redacted by the agent.

Log level comes from `RUST_LOG` (default `info`). Static site deploys read S3 credentials from the
standard AWS chain (`AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`, a profile, or an instance role).

## Installing on a host

```bash
cargo build --release                       # thin LTO, stripped
sudo install -m 0755 target/release/transform-agent /usr/local/bin/
sudo useradd --system --home /var/lib/transform-agent --shell /usr/sbin/nologin transform-agent
sudo usermod -aG docker transform-agent     # see the security notes below
sudo install -d -m 0750 -o root -g transform-agent /etc/transform-agent
sudo install -m 0640 -g transform-agent deploy/config.example.toml /etc/transform-agent/config.toml
# edit config.toml; put agent.pem, agent.key and ca.pem next to it (key mode 0640, group transform-agent)
sudo install -m 0644 deploy/transform-agent.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now transform-agent
journalctl -u transform-agent -f
```

The unit restarts the agent if it exits, creates `/var/lib/transform-agent` for it, and runs it with
no capabilities, a read-only filesystem except its state directory, and only unix and IP sockets.

## What the agent does

| Command | Behavior |
|---|---|
| `DeployContainer` | Validates the request (nothing is touched if it is refused), pulls the image, stops the current container and holds it aside as `transform-<app>-PREV`, starts the new one, and waits for its health check (HTTP, TCP, the image's own `HEALTHCHECK`, or "still running after 5 s"). A process that exits and is restarted during the wait fails it, and a TCP check does not count a connection that is closed at once (Docker's port proxy accepts for a container that listens on nothing). On failure, timeout or cancel it removes the new container and restores the old one; the error carries the last 50 log lines with secrets masked. Containers get an `unless-stopped` restart policy and the isolation described below. |
| `StopContainer`, `ContainerStatus` | By app name. |
| `StreamLogs` | Snapshot or follow, with `tail` and `since_unix`. Secret values from the deploy's `secret_keys` are masked as `****`, even when split across chunks. Output is batched to 64 KiB or 200 ms. |
| `DeployStaticSite` | Downloads a `tar.gz`, verifies its sha256, extracts it defensively, hashes files with blake3, compares with the manifest stored beside the site, and uploads only what changed (assets before HTML). Removed files are deleted, then the manifest is written last, so a failed deploy retries cleanly. |
| `Cancel` | Cancels an in-flight command by request id. Deploys roll back. |

Every command is answered with `CommandAccepted`, optional `Progress`, then exactly one `CommandResult`
or `CommandError`. On every (re)connect the agent first sends `Hello`, listing the managed containers
it finds, so the control plane can reconcile. Heartbeats go every `heartbeat_secs`; reconnects back
off from 1 s to 60 s with jitter. In-flight commands are cancelled when a session drops.

Containers are named `transform-<app>` and carry the labels `transform.managed=true`,
`transform.app` and `transform.deploy_id`. **The agent only ever touches containers with that label.**
A same-named container it did not create is left alone and the command fails with `ALREADY_EXISTS`.

### Isolation for multi-tenant hosts

Every container the agent starts gets, whatever the control plane asks for: `no-new-privileges`, and
`NET_RAW`, `MKNOD`, `SYS_CHROOT`, `AUDIT_WRITE` and `SETFCAP` dropped from its capability set (the
container keeps `NET_BIND_SERVICE` and the rest of Docker's defaults). On request, per `DeployContainer`:

| Field | Effect |
|---|---|
| `resources` | `nano_cpus`, `memory_bytes` (hard limit; swap is disabled with it; Docker's minimum is 6 MiB) and `pids_limit`. 0 means no limit for that resource. |
| `network` | A group name, normally an organization id. The container joins the Docker bridge network `transform-net-<network>` (created on first use, labelled `transform.managed=true`) under its app name. Containers of different groups cannot reach each other, by name or by address; one group's containers can. A network with that name that the agent did not create is refused (`ALREADY_EXISTS`). Empty = Docker's default bridge. |
| `ports[].host_ip` | The address the host port is published on, e.g. the host's private IP so that only the edge router can reach it. Health checks connect to that address. Empty = every interface (the old behaviour). |
| `labels` | Extra container labels. Keys under `transform.` are reserved and refused. |

These do **not** stop a container from reaching the host itself, other machines on the private network
or a cloud metadata service through NAT: put that policy in the host's firewall (for example in
Docker's `DOCKER-USER` chain). `tests/isolation.rs` checks all of the above against real Docker.

`Hello` also describes the machine (`HostInfo`): CPU count, total memory, the private address
(`--private-ip`, or detected) and the labels from `--labels`, which the control plane uses for placement.

Metrics (host CPU, memory, root disk, load; per container CPU, memory, network, restarts) are pushed
unprompted and dropped, never queued, when the outbound queue is full.

## Security notes

- **mTLS is the default.** The agent refuses to start without a client certificate, key and CA unless
  `--insecure` is passed. The control plane must present a certificate the agent's CA vouches for, and
  the agent's certificate must be signed by the CA the control plane trusts. `tests/mtls.rs` checks both
  directions.
- **Docker access is root access.** Anything that can use the Docker socket can mount the host
  filesystem. Treat control-plane credentials accordingly; the agent runs whatever images it is told to.
- **Secrets.** Secret env values live in container environments and in agent memory. They are never
  written to `state.json`, and after an agent restart they are rebuilt from the saved key names plus the
  running container. Redaction covers values of 6 bytes or more, and cannot catch a secret that is
  re-encoded (URL-escaped, base64) by the application. If two secrets overlap tail-to-head exactly at a
  chunk boundary, the first wins and the rest of the second can remain visible.
- **Artifacts.** The sha256 must match, and extraction refuses `..`, absolute paths, symlinks, hard links,
  duplicate entries and archives past the size and entry limits (2 GiB packed, 4 GiB unpacked, 200,000
  entries).
- **Dev certificates** from `scripts/gen-dev-certs.sh` keep the CA key beside the leaf keys. Use a real
  PKI in production.

## Testing

All tests live under `tests/`; none are inline in `src/`.

```bash
cargo test                                                       # unit, session, mTLS, config
DOCKER_TESTS=1 cargo test --test docker --test isolation -- --ignored   # needs Docker and network
S3_TESTS=1 cargo test --test static_site -- --ignored            # starts an S3 mock container
cargo clippy --all-targets -- -D warnings
```

| Path | Covers |
|---|---|
| `tests/unit/` | redaction, state file, deploy validation and health planning, archive extraction, hashing, sync logic against an in-memory store, metric calculations |
| `tests/session.rs` | the agent against an in-process fake control plane: hello, heartbeats, reconnects, command errors, metrics |
| `tests/mtls.rs` | real certificates: matching accepted, wrong CA either way rejected, plaintext refused |
| `tests/config.rs` | the shipped example config and config rules, through the built binary |
| `tests/docker.rs` | deploy, rollback, cancel, logs, restart recovery, foreign-container safety, metrics (opt in) |
| `tests/isolation.rs` | limits, hardening, per-group networks, bound addresses, refused requests, foreign networks, the host description in Hello (opt in, except the last) |
| `tests/static_site.rs` | the full site pipeline against an S3 mock (opt in) |

The Docker tests only create and remove containers named `transform-agent-it-*` / `transform-agent-it-*-PREV` and networks named `transform-net-agent-it-*`.

## Troubleshooting

- `mTLS requires tls_cert, tls_key and tls_ca`: set all three, or use `--insecure` for development.
- `cannot create state directory ...`: the service user cannot write `state_dir`; under systemd the unit creates it for you.
- `session failed ... certificate`: check that the agent's CA is the one that signed the control plane's
  certificate, and that `tls_domain` matches a name in it.
- `ALREADY_EXISTS ... not managed by this agent`: a container named `transform-<app>` already exists on
  the host without our label; rename it or choose another app name.
- `HEALTH_CHECK_FAILED`: the error's detail holds the container's last log lines; the previous version is
  already back.
