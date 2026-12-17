// Package github_test exercises the GitHub integration end to end: signed
// webhooks, the job queue, push resolution, and the connect flows, against a
// real Postgres, real git served over HTTP, and a fake GitHub. DOCKER_TESTS=1.
package github_test

import (
	"os"
	"testing"

	"transform-deploy/control-plane/tests/support"
)

func TestMain(m *testing.M) {
	code := m.Run()
	support.Shutdown()
	os.Exit(code)
}
