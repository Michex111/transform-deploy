// Package api_test runs the whole api role against real Postgres and a fake
// identity provider. All tests need DOCKER_TESTS=1.
package api_test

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
