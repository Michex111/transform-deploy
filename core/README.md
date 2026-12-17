# core

Code the control plane (`../control-plane`) and the `transform` command (`../cli`) share, as the Go module
`transform-deploy/core`:

| Package | |
|---|---|
| `glob` | the watch-pattern language |
| `spec` | parse and validate `transform.yaml`, canonical JSON, the JSON Schema |
| `watch` | which files select a service, `content_key`, `release_key`, decisions and explanations |
| `gitmirror` | blobless bare mirrors of a repository; `ls-tree`, `diff`, checkout |
| `tests/support` | git repositories built on the fly (used by the tests of all three modules) |

Tests live in `tests/`. `make lint test`.
