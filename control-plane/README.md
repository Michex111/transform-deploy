# control-plane

The control plane for the Transform deploy platform (Go). It receives GitHub push
webhooks, works out which services' watched folders changed, builds only those, and
tells host agents (`../host-agent`) to deploy them. See [PLAN.md](PLAN.md) for the
design and the phase list; this file is only about working in the repo.

## Setup

Go is installed in user space; there is nothing global to install.

```bash
export PATH=$HOME/.local/go/bin:$PATH     # the Makefile also sets this
make help
```

Dev tools (buf, sqlc, goose, golangci-lint, oapi-codegen, the protobuf plugins) are
`go tool` dependencies pinned in `go.mod`, so `go tool buf ...` always uses the pinned
version.

## Everyday commands

| Command | What it does |
|---|---|
| `make gen` | regenerate `gen/` from `../proto/deployer.proto` (generated files are committed) |
| `make build` | build `transform-cp` and `transform` into `bin/` |
| `make test` | tests that need no Docker |
| `make test-docker` | everything, including Docker-backed tests (`DOCKER_TESTS=1`) |
| `make lint` | layout check, `go vet`, golangci-lint |
| `make dev` / `make down` | start / stop Postgres, registry and S3 mock for local work |
| `make clean-it` | remove containers left behind by an interrupted Docker test |

## The `transform` command

```bash
make build
bin/transform config validate            # check ./transform.yaml, including paths against HEAD
bin/transform why                        # which files are inputs of each service, and which pattern selects them
bin/transform why --base <deployed-sha>  # what a push from that commit to HEAD would build, and why
bin/transform config schema > transform.schema.json   # for editor autocompletion
```

Watch patterns are gitignore-style: `services/api/**`, `packages/shared`, `!**/*.md`; the last
pattern that matches a file wins. The full rules are in the package comment of `internal/glob`.

## Rules

- **All tests live in `tests/`.** No `_test.go` under `internal/`, `cmd/` or `gen/`;
  `make lint` fails if one appears. Items a test needs are exported. Shared helpers
  are in `tests/support/`.
- Docker-backed tests skip unless `DOCKER_TESTS=1`, and only create containers named
  `cp-it-*` labeled `cp-it=true`. The machine also runs unrelated `transform-*`
  containers; never touch them.
- The shared proto is not edited from here. `buf.gen.yaml` supplies `go_package`.

## Dev stack ports (all on 127.0.0.1)

| Service | Port |
|---|---|
| Postgres (`cp`/`cp`/`cp`) | 15432 |
| Registry | 15000 |
| S3 mock (bucket `cp-dev`) | 19090 |
| BuildKit (`--profile build`) | 11234 |

These avoid 5432 and 8080, which other stacks on this machine already use.
