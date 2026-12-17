// Package support holds helpers shared by the tests under tests/.
package support

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// PostgresImage matches the dev compose file.
const PostgresImage = "postgres:16.10-alpine"

func init() {
	// The reaper is a helper container named reaper_*, which breaks the rule that
	// tests only create cp-it-* containers. Cleanup is t.Cleanup plus `make clean-it`.
	if os.Getenv("TESTCONTAINERS_RYUK_DISABLED") == "" {
		_ = os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	}
}

// RequireDocker skips the test unless DOCKER_TESTS=1.
func RequireDocker(t testing.TB) {
	t.Helper()
	if os.Getenv("DOCKER_TESTS") != "1" {
		t.Skip("set DOCKER_TESTS=1 to run Docker-backed tests")
	}
}

// Postgres starts a throwaway Postgres named cp-it-pg-<random>, labeled cp-it=true,
// removed when the test ends, and returns its connection string.
func Postgres(t testing.TB) string {
	t.Helper()
	RequireDocker(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	ctr, err := postgres.Run(ctx, PostgresImage,
		postgres.WithDatabase("cp"),
		postgres.WithUsername("cp"),
		postgres.WithPassword("cp"),
		testcontainers.WithName("cp-it-pg-"+randHex(4)),
		testcontainers.WithLabels(map[string]string{"cp-it": "true"}),
		// Publish on loopback only; the database has a throwaway password.
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.PortBindings = network.PortMap{
				network.MustParsePort("5432/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1")}},
			}
		}),
		// Postgres starts a temporary server during init and then restarts, so
		// "port open" is not enough: wait for the second ready line.
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(90*time.Second),
			wait.ForListeningPort("5432/tcp"),
		),
	)
	if ctr != nil {
		t.Cleanup(func() {
			cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
			defer ccancel()
			_ = ctr.Terminate(cctx)
		})
	}
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres connection string: %v", err)
	}
	return dsn
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
