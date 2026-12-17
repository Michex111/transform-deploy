// Package gateway_test exercises the agent gateway over real mutual TLS against
// a real Postgres, with a scriptable fake agent and (when built) the real Rust agent.
package gateway_test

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
