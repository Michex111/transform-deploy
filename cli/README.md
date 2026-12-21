# transform (command line)

The command line client for the Transform control plane (`../control-plane`). Go module
`transform-deploy/cli`; the code it shares with the control plane (reading `transform.yaml`, deciding which
services a change affects) is in `../core`.

```bash
make build                       # bin/transform
make lint test                   # layout check, vet, golangci-lint; all tests
```

## Signing in

```bash
transform login --server https://deploy.example.com     # opens your browser
transform login --server https://deploy.example.com --no-browser   # prints the address instead
echo "$API_KEY" | transform login --server https://deploy.example.com --with-token
transform whoami
transform logout
```

The browser flow is OAuth authorization code with PKCE over a redirect to `127.0.0.1` on this machine (ports
53682-53689 must not all be taken). On a remote machine, forward that port or use `--with-token`. The sign-in is
kept in `$TRANSFORM_CONFIG_DIR`, else `$XDG_CONFIG_HOME/transform`, else `~/.config/transform`, in
`credentials.json` (mode 0600). For CI set `TRANSFORM_TOKEN` (an identity API key or access token) and
`TRANSFORM_SERVER`; nothing is written to disk then.

## In a repository

```bash
transform link                    # connect this checkout to its project (from the "origin" remote)
transform status                  # every service: latest deployment, deployed commit, URL
transform deploy                  # deploy the head of the production branch; --env, --force, --no-wait via --wait=false
transform deploy api              # deploy only the api service; the others are left alone
transform deploy --sha 3fa9c1e    # an older commit that is in the branch's history (not one from another branch)
transform deploy-hooks create ci  # an address that deploys production when called; shown once, keep it secret
transform deploy-hooks            # the hooks (never their addresses); revoke <name> --yes stops one for good
transform protection link api-staging-acme.apps.example.com --hours 48  # lets one person open a protected preview
transform deploys api             # recent deployments
transform rollback api            # back to the last good build (--to <deployment id>)
transform logs api -f             # running output; --build for the latest build's log
transform shell api                    # a shell in the running service (needs a plan with shells); `~.` at the start of a line disconnects
transform shell api -- ls -l /app      # one command, with its output and its exit status; --instance N picks a copy; -t / -T force or refuse a terminal
transform connect api            # where it is reached, the DNS records still to create, its deploy hooks, commands to copy
transform instances api           # the copies of a service: size, and each one's host, state, uptime and restarts
transform scale api 3             # run 3 copies; the ones that run are not restarted (--wait=false to not follow)
transform size api                # the sizes the plan offers; `transform size api starter` changes it
transform disk api                # the persistent disk: size, what it holds, the host it lives on
transform disk attach api /data 10Gi   # attach one (the service restarts with it); resize api 20Gi grows it (never shrinks)
transform disk detach api         # take it away; the data is kept for a while (--delete removes it now; --yes skips the question)
transform metrics api             # CPU, memory, network, requests, latency: now, average, peak and a chart; --since 6h, --watch
transform logs api --since 2h --grep timeout --stream stderr   # search the stored history
transform logs api --deploy <deployment-id>                    # what one release wrote
transform env list api
transform env set api LOG_LEVEL=debug
transform env set api DATABASE_URL --secret      # the value is read from standard input
transform env unset api LOG_LEVEL
transform env import api .env      # shows what a .env file would change, then applies it as one change (--dry-run, --prune, --secret KEY, --yes)
transform domains add api app.example.com        # prints the DNS records to create
transform domains verify api app.example.com
transform events                                 # what happened to this project's services; -f follows live
transform events api --kind deploy.failed --since 2h
transform events api --kind instance.crashed       # crashes, out-of-memory kills, restarts, failing health checks
transform events --all-projects                  # the whole organization, plan changes included
transform deployment 3fa9c1                      # one deployment: where it ran, the container's last output
transform cancel 3fa9c1                          # stop a deployment that has not finished
transform pushes                                 # the push timeline: what was decided for every service, and why
transform settings api                           # each setting, its value, and whether it comes from transform.yaml, an override or the default
transform settings api set run.command="node dist/server.js" run.health.http=/healthz    # an override for this environment; redeploys without building
transform settings api unset run.command         # back to what transform.yaml says
transform suspend api                            # stop it: its addresses answer 503 and nothing deploys it until resumed
transform resume api
transform delete api --yes                       # stopped and out of use; pushes do not bring it back (history is kept)
transform restore api
transform environments                           # the branches that deploy
transform environments add staging --branch develop
transform environments set staging --auto-deploy off    # pushes are held back; deploy by hand
transform environments remove staging --yes      # only once nothing runs in it
transform plan                                   # what your organization's plan includes (--all compares plans)
transform plan set pro --org acme                # platform administrators
transform why --base <deployed-sha>              # offline: what a push would build, and why
transform config validate
transform hosts                                  # platform administrators
```

A deploy hook is called with `curl -X POST <address>` (add `?sha=COMMIT` or `?service=NAME` as above); a hook
answers at most once every 10 seconds. Only a hash of the address is kept, so it cannot be shown again. A plan
with no room for another service does not create it: the push's check run says which services were left out.

A service that runs in several environments needs `--env` unless one of them is `production`. Every command
accepts `--json` (machine-readable output), `--server`, `--org` and `--project owner/repo`. Exit status: 0 on
success, 1 when the command ran and something failed (a failed deployment included), 2 for a usage error.

The link is stored inside `.git` (`transform-link.json`), so it is never committed and each clone is linked
separately.

Ids are the first characters `transform deploys` prints (at least 4); a whole id also works from outside a
repository. `events -f` shows the newest events and then follows; if the connection drops it reconnects and
continues after the last event shown, so nothing is missed or printed twice. `--json` prints one event per
line. A request the organization's plan does not allow is answered with the plan that does. A client that makes too many
requests (or whose credentials keep failing) is told to wait: the message says for how many seconds, and the command fails
without retrying (`events -f` and other followers back off and reconnect by themselves). `transform plan` also shows the
builds per day and custom domains the plan allows; a push whose build is over the daily quota is shown by `pushes` with
the reason.

`settings` changes only what is allowed per environment (`run.command`, `run.port`, `run.health.http`,
`run.resources.*`; `build.command` for static sites). Values are never written to the timeline or audit log,
only the names. Command changes redeploy without rebuilding. `suspend` and `delete` stop the container;
`delete` and `environments remove` ask first (`--yes` skips the question; without a terminal and without
`--yes` they refuse). A deleted service that is still in `transform.yaml` stays deleted until `restore`.

## Sandboxes

Short-lived, hardened machines for code you do not trust yet (a coding agent, a script, what a model wrote). They
belong to the organization, so no link is needed.

```bash
id=$(transform sandbox create --runtime node22 --repo https://github.com/acme/app --timeout 1h --port 3000)
transform sandbox exec $id -- npm test         # one command in /workspace; its exit status is the command's
transform sandbox shell $id                    # a terminal; `~.` at the start of a line disconnects
transform sandbox snapshot $id --name deps     # keep its files; `create --snapshot <id>` starts from them
transform sandbox extend $id 30m               # more time, up to the plan's longest
transform sandbox stop $id                     # stop it (list, logs, get, delete, snapshots, delete-snapshot too)
```

`create` waits until the sandbox is ready (`--no-wait` does not) and prints its id; `--env KEY=VALUE` and
`--secret KEY=VALUE` set variables that every command and shell sees. A running sandbox can be named instead of its id.

## Notes

- `https` is required unless the server is on this machine. A redirect to another host is never followed with
  a token.
- Terminal control sequences in build logs, container output and error messages are removed before printing
  (`transform logs --raw` keeps them).
- Secrets are only read from standard input, never from arguments, and are never printed.
- Tests live in `tests/`, like everywhere in this repository. The end-to-end tests that run the real binary
  against a real control plane are in `../control-plane/tests/integration/deploy/cli_test.go`.
