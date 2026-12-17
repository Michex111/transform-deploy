package builder_test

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
