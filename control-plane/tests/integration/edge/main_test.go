// Package edge_test checks the router's pieces that need more than a function call: static sites read
// from a real S3 server, and TLS (files, and certificates obtained on demand).
package edge_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(m.Run()) }
