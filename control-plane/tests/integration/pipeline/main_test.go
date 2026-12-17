// Package pipeline_test runs push resolution against real Postgres, real git
// repositories served over smart HTTP, and a fake GitHub. DOCKER_TESTS=1 needed.
package pipeline_test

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
