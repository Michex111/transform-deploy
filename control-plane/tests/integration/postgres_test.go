package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/tests/support"
)

// Proves the Docker test harness: starts Postgres, connects, runs a query.
func TestPostgresHarness(t *testing.T) {
	dsn := support.Postgres(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	var version string
	if err := conn.QueryRow(ctx, "select current_setting('server_version')").Scan(&version); err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(version) < 2 || version[:2] != "16" {
		t.Fatalf("server_version = %q, want 16.x", version)
	}
}
