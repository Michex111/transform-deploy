// Package support holds helpers shared by the tests under tests/.
package support

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
	ctr, dsn, err := startPostgres()
	if ctr != nil {
		t.Cleanup(func() { terminate(ctr) })
	}
	if err != nil {
		t.Fatal(err)
	}
	return dsn
}

func terminate(ctr *postgres.PostgresContainer) {
	cctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = ctr.Terminate(cctx)
}

func startPostgres() (*postgres.PostgresContainer, string, error) {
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
	if err != nil {
		return ctr, "", fmt.Errorf("start postgres: %w", err)
	}
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return ctr, "", fmt.Errorf("postgres connection string: %w", err)
	}
	return ctr, dsn, nil
}

// One container serves a whole test package: Database hands each test its own
// freshly created database, so tests stay isolated without paying a container
// start (seconds) per test. Call Shutdown from TestMain.
var shared struct {
	once sync.Once
	ctr  *postgres.PostgresContainer
	dsn  string
	err  error
}

// Database creates an empty database on the shared container and returns its DSN.
// The database is dropped when the test ends.
func Database(t testing.TB) string {
	t.Helper()
	RequireDocker(t)
	shared.once.Do(func() { shared.ctr, shared.dsn, shared.err = startPostgres() })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	admin, err := pgx.Connect(ctx, shared.dsn)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	name := "t_" + randHex(6)
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		c, err := pgx.Connect(cctx, shared.dsn)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(cctx) }()
		_, _ = c.Exec(cctx, "drop database if exists "+name+" with (force)")
	})

	u, err := url.Parse(shared.dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// Shutdown removes the shared container. Call it from TestMain after m.Run().
func Shutdown() {
	if shared.ctr != nil {
		terminate(shared.ctr)
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
