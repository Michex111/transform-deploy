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
transform deploy api              # only follow the api service
transform deploys api             # recent deployments
transform rollback api            # back to the last good build (--to <deployment id>)
transform logs api -f             # running output; --build for the latest build's log
transform env list api
transform env set api LOG_LEVEL=debug
transform env set api DATABASE_URL --secret      # the value is read from standard input
transform env unset api LOG_LEVEL
transform domains add api app.example.com        # prints the DNS records to create
transform domains verify api app.example.com
transform events                                 # what happened to this project's services; -f follows live
transform events api --kind deploy.failed --since 2h
transform events --all-projects                  # the whole organization, plan changes included
transform deployment 3fa9c1                      # one deployment: where it ran, the container's last output
transform cancel 3fa9c1                          # stop a deployment that has not finished
transform pushes                                 # the push timeline: what was decided for every service, and why
transform plan                                   # what your organization's plan includes (--all compares plans)
transform plan set pro --org acme                # platform administrators
transform why --base <deployed-sha>              # offline: what a push would build, and why
transform config validate
transform hosts                                  # platform administrators
```

A service that runs in several environments needs `--env` unless one of them is `production`. Every command
accepts `--json` (machine-readable output), `--server`, `--org` and `--project owner/repo`. Exit status: 0 on
success, 1 when the command ran and something failed (a failed deployment included), 2 for a usage error.

The link is stored inside `.git` (`transform-link.json`), so it is never committed and each clone is linked
separately.

Ids are the first characters `transform deploys` prints (at least 4); a whole id also works from outside a
repository. `events -f` shows the newest events and then follows; if the connection drops it reconnects and
continues after the last event shown, so nothing is missed or printed twice. `--json` prints one event per
line. A request the organization's plan does not allow is answered with the plan that does.

## Notes

- `https` is required unless the server is on this machine. A redirect to another host is never followed with
  a token.
- Terminal control sequences in build logs, container output and error messages are removed before printing
  (`transform logs --raw` keeps them).
- Secrets are only read from standard input, never from arguments, and are never printed.
- Tests live in `tests/`, like everywhere in this repository. The end-to-end tests that run the real binary
  against a real control plane are in `../control-plane/tests/integration/deploy/cli_test.go`.
