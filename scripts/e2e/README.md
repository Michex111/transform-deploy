# End-to-end harness

Brings the whole platform up on this machine so you can test it by hand, and checks that it is alive.

```bash
scripts/e2e/run_e2e.sh --keep      # start everything, run the smoke checks, leave it running
scripts/e2e/run_e2e.sh             # the same, then stop it again
scripts/e2e/start_e2e.sh           # start only (--no-worker --no-edge --no-agent --no-web)
scripts/e2e/smoke.sh -k dashboard  # the checks alone, against a running stack (--list shows them)
scripts/e2e/stop_e2e.sh            # stop the processes; --deps also stops Postgres/registry/S3, --purge wipes their data
```

| Piece | How it runs | Address |
|---|---|---|
| Postgres, registry, S3 mock | `docker compose` (`control-plane/deploy/compose.dev.yaml`, project `cp-dev`) | 15432, 15000, 19090 |
| transform-identity | **must already be running** (`~/transform-identity`, port 8100) | http://localhost:8100 |
| api + dashboard | `transform-cp api`, serving `web/dist` (`CP_WEB_DIR`) | http://127.0.0.1:8081 |
| worker | `transform-cp worker` (only with a GitHub App) | |
| edge router | `transform-cp edge` | http://&lt;service&gt;-&lt;org&gt;.apps.localtest.me:18080 |
| host agent | `host-agent` (Rust), mTLS to the api's gateway on 7443 | |

On the first run the harness writes `.env.e2e` (git-ignored, mode 600) with fresh `CP_SESSION_SECRET` and
`CP_SECRETS_KEYS`, registers the control plane as an OAuth client at the local identity service, creates a test
account there (its login is printed at the end of `--keep` runs and kept in `.e2e-run/test-user.env`), and makes
that account a platform administrator. State, logs and binaries live in `.e2e-run/` (git-ignored).

Variables (all optional, see `env.example`): `E2E_ENV_FILE`, `E2E_API_HOST`, `E2E_API_PORT`, `E2E_BASE_URL`,
`E2E_IDENTITY_URL`, `E2E_GATEWAY_URL`, `E2E_EDGE_PORT`, `E2E_EDGE_DOMAIN`, `E2E_AGENT_PORT`, `E2E_AGENT_ID`,
`E2E_AGENT_PRIVATE_IP`, `E2E_AGENT_PROFILE`, `E2E_RUN_DIR`, plus any `CP_*` setting. What is exported in your shell
wins over the file.

**GitHub.** Importing a repository, building and deploying need a GitHub App (control-plane/README.md, "GitHub").
Put `CP_GITHUB_*` and a tunnel's `CP_PUBLIC_URL` in `.env.e2e`; without them the worker is not started and the rest
of the platform still runs.

**Needs** Docker, Go (`~/.local/go/bin`), Node (for the dashboard build), Rust (for the agent), and a control plane
that serves the dashboard (`CP_WEB_DIR`). The script warns when the build it started does not.
