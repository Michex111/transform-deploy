// Package builds_test runs the build worker's logic against real Postgres, real
// git served over HTTP by a fake GitHub, and a registry that checks tokens. The
// builder itself is a stand-in here; builder_test.go in ../builder uses real
// BuildKit. DOCKER_TESTS=1 is needed for the database.
package builds_test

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
