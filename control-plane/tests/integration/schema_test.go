package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/tests/support"
)

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c
}

func TestMigrationsApplyTwiceAndRoundTrip(t *testing.T) {
	dsn := support.Postgres(t)
	c := ctx(t)

	if err := store.Migrate(c, dsn); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(c, dsn); err != nil {
		t.Fatalf("second migrate should be a no-op: %v", err)
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn := stdlib.OpenDB(*cfg)
	defer func() { _ = conn.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, conn, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(c, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(c, `select count(*) from information_schema.tables where table_schema='public' and table_name <> 'goose_db_version' and table_name not like 'river\_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("down left %d tables behind", n)
	}
	if _, err := p.Up(c); err != nil {
		t.Fatalf("up after down: %v", err)
	}
}

// fixture inserts two organizations, each with an installation, a project, an
// environment and a service, using plain SQL so the test does not depend on the
// query layer.
type fixture struct {
	conn *sql.DB
	org  [2]string
	inst [2]string
	proj [2]string
	env  [2]string
	svc  [2]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := support.Postgres(t)
	c := ctx(t)
	if err := store.Migrate(c, dsn); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{conn: stdlib.OpenDB(*cfg)}
	t.Cleanup(func() { _ = f.conn.Close() })

	slugs := [2]string{"alpha", "bravo"}
	for i := range 2 {
		f.one(t, &f.org[i], `insert into orgs (slug, name) values ($1, $1) returning id`, slugs[i])
		f.one(t, &f.inst[i], `insert into git_installations (org_id, provider, installation_id, account_login) values ($1, 'github', $2, 'x') returning id`, f.org[i], 100+i)
		f.one(t, &f.proj[i], `insert into projects (org_id, installation_id, repo_id, full_name) values ($1, $2, $3, 'o/r') returning id`, f.org[i], f.inst[i], 200+i)
		f.one(t, &f.env[i], `insert into environments (org_id, project_id, name, branch) values ($1, $2, 'production', 'main') returning id`, f.org[i], f.proj[i])
		f.one(t, &f.svc[i], `insert into services (org_id, project_id, name, type) values ($1, $2, 'api', 'container') returning id`, f.org[i], f.proj[i])
	}
	return f
}

func (f *fixture) one(t *testing.T, dst *string, q string, args ...any) {
	t.Helper()
	if err := f.conn.QueryRowContext(context.Background(), q, args...).Scan(dst); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) exec(q string, args ...any) error {
	_, err := f.conn.ExecContext(context.Background(), q, args...)
	return err
}

func code(err error) string {
	var pe *pgconn.PgError
	if err != nil && asPg(err, &pe) {
		return pe.Code
	}
	return ""
}

func asPg(err error, target **pgconn.PgError) bool {
	for err != nil {
		if pe, ok := err.(*pgconn.PgError); ok { //nolint:errorlint // walking the chain by hand keeps this helper dependency-free
			*target = pe
			return true
		}
		u, ok := err.(interface{ Unwrap() error }) //nolint:errorlint // see above
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

const fkViolation = "23503"

func TestDatabaseRefusesCrossOrgReferences(t *testing.T) {
	f := newFixture(t)

	cases := []struct {
		name string
		sql  string
		args []any
	}{
		{"project using another org's installation",
			`insert into projects (org_id, installation_id, repo_id, full_name) values ($1, $2, 999, 'o/x')`,
			[]any{f.org[0], f.inst[1]}},
		{"environment in another org's project",
			`insert into environments (org_id, project_id, name, branch) values ($1, $2, 'staging', 'dev')`,
			[]any{f.org[0], f.proj[1]}},
		{"service in another org's project",
			`insert into services (org_id, project_id, name, type) values ($1, $2, 'web', 'static')`,
			[]any{f.org[0], f.proj[1]}},
		{"service env pairing a service with another project's environment",
			`insert into service_envs (org_id, project_id, service_id, environment_id) values ($1, $2, $3, $4)`,
			[]any{f.org[0], f.proj[0], f.svc[0], f.env[1]}},
		{"service env for another org's service",
			`insert into service_envs (org_id, project_id, service_id, environment_id) values ($1, $2, $3, $4)`,
			[]any{f.org[1], f.proj[0], f.svc[0], f.env[0]}},
		{"build for another org's service",
			`insert into builds (org_id, service_id, content_key, sha) values ($1, $2, 'k', 's')`,
			[]any{f.org[0], f.svc[1]}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := f.exec(tc.sql, tc.args...)
			if err == nil {
				t.Fatal("database accepted a cross-organization reference")
			}
			if got := code(err); got != fkViolation {
				t.Fatalf("want foreign key violation %s, got %q (%v)", fkViolation, got, err)
			}
		})
	}

	// The same statements with matching organizations succeed, so the failures
	// above are about the organization and not a typo in the test.
	if err := f.exec(`insert into environments (org_id, project_id, name, branch) values ($1, $2, 'staging', 'dev')`, f.org[0], f.proj[0]); err != nil {
		t.Fatalf("control insert failed: %v", err)
	}
	if err := f.exec(`insert into service_envs (org_id, project_id, service_id, environment_id) values ($1, $2, $3, $4)`, f.org[0], f.proj[0], f.svc[0], f.env[0]); err != nil {
		t.Fatalf("control insert failed: %v", err)
	}
}

func TestInstallationCannotBeClaimedTwice(t *testing.T) {
	f := newFixture(t)
	err := f.exec(`insert into git_installations (org_id, provider, installation_id, account_login) values ($1, 'github', 100, 'x')`, f.org[1])
	if code(err) != "23505" {
		t.Fatalf("want unique violation, got %v", err)
	}
}

func TestOrgSlugMustBeADNSLabel(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{"A", "ab", "Up-per", "-lead", "trail-", "dou--ble", "has_underscore", "1starts-with-digit", "with.dot", "this-slug-is-far-too-long-for-a-dns-label"} {
		if err := f.exec(`insert into orgs (slug, name) values ($1, 'n')`, bad); code(err) != "23514" {
			t.Errorf("slug %q: want check violation, got %v", bad, err)
		}
	}
	for _, ok := range []string{"abc", "my-team", "team-42"} {
		if err := f.exec(`insert into orgs (slug, name) values ($1, 'n')`, ok); err != nil {
			t.Errorf("slug %q rejected: %v", ok, err)
		}
	}
}

func TestBuildCacheAllowsOneSuccessPerContentKey(t *testing.T) {
	f := newFixture(t)
	ins := `insert into builds (org_id, service_id, content_key, sha, status, image_digest) values ($1, $2, 'k1', 's', $3, 'sha256:x')`
	if err := f.exec(ins, f.org[0], f.svc[0], "succeeded"); err != nil {
		t.Fatal(err)
	}
	if err := f.exec(ins, f.org[0], f.svc[0], "succeeded"); code(err) != "23505" {
		t.Fatalf("second successful build with the same key must be refused, got %v", err)
	}
	// Failed and queued builds of the same key are fine: only success is cached.
	if err := f.exec(`insert into builds (org_id, service_id, content_key, sha, status) values ($1, $2, 'k1', 's', 'failed')`, f.org[0], f.svc[0]); err != nil {
		t.Fatalf("failed build with same key: %v", err)
	}
	// A succeeded build must carry an artifact.
	err := f.exec(`insert into builds (org_id, service_id, content_key, sha, status) values ($1, $2, 'k2', 's', 'succeeded')`, f.org[0], f.svc[0])
	if code(err) != "23514" {
		t.Fatalf("succeeded build without artifact: want check violation, got %v", err)
	}
}

func TestDeletingAnOrgRemovesItsTenantRows(t *testing.T) {
	f := newFixture(t)
	if err := f.exec(`insert into builds (org_id, service_id, content_key, sha) values ($1, $2, 'k', 's')`, f.org[0], f.svc[0]); err != nil {
		t.Fatal(err)
	}
	if err := f.exec(`delete from orgs where id = $1`, f.org[0]); err != nil {
		t.Fatalf("delete org: %v", err)
	}
	for _, tbl := range []string{"git_installations", "projects", "environments", "services", "builds"} {
		var n int
		if err := f.conn.QueryRowContext(context.Background(), `select count(*) from `+tbl+` where org_id = $1`, f.org[0]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d rows survived the organization", tbl, n)
		}
	}
	var n int
	if err := f.conn.QueryRowContext(context.Background(), `select count(*) from projects where org_id = $1`, f.org[1]).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the other organization lost data: n=%d err=%v", n, err)
	}
}
