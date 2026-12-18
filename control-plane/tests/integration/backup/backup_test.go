// Package backup_test runs the backup scripts in deploy/backup against a real Postgres, the way
// an operator would: from a container that has the PostgreSQL client tools.
package backup_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/tests/support"
)

// sh runs a script of deploy/backup in a container that shares the host's network (the test
// database listens on a local port) and returns its combined output.
func sh(t *testing.T, dir string, env map[string]string, script string, args ...string) (string, error) {
	t.Helper()
	scripts, err := filepath.Abs("../../../deploy/backup")
	if err != nil {
		t.Fatal(err)
	}
	a := []string{"run", "--rm", "--network", "host", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-v", scripts + ":/s:ro", "-v", dir + ":/b", "-e", "HOME=/tmp"}
	for k, v := range env {
		a = append(a, "-e", k+"="+v)
	}
	a = append(a, support.PostgresImage, "sh", "/s/"+script)
	a = append(a, args...)
	out, err := exec.CommandContext(context.Background(), "docker", a...).CombinedOutput()
	return string(out), err
}

func seeded(t *testing.T) (dsn string) {
	t.Helper()
	dsn = support.Database(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	for _, slug := range []string{"acme", "bravo", "charlie"} {
		if _, err := c.Exec(ctx, `insert into orgs (slug, name) values ($1, $1)`, slug); err != nil {
			t.Fatal(err)
		}
	}
	return dsn
}

func dumps(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "transform-cp-*.dump"))
	return m
}

func TestABackupRestoresIntoAScratchDatabaseWithItsData(t *testing.T) {
	dsn := seeded(t)
	dir := t.TempDir()

	out, err := sh(t, dir, map[string]string{"DATABASE_URL": dsn, "BACKUP_DIR": "/b"}, "backup.sh")
	if err != nil || !strings.Contains(out, "backup ok") {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	files := dumps(t, dir)
	if len(files) != 1 {
		t.Fatalf("dumps: %v", files)
	}
	if _, err := os.Stat(files[0] + ".sha256"); err != nil {
		t.Errorf("no checksum written: %v", err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("the backup directory is %v: dumps hold every organization's data and must be private", st.Mode().Perm())
	}
	if st, _ := os.Stat(files[0]); st.Mode().Perm()&0o077 != 0 {
		t.Errorf("the dump is readable by others: %v", st.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.partial")); len(left) != 0 {
		t.Errorf("a partial file was left behind: %v", left)
	}

	out, err = sh(t, dir, map[string]string{"ADMIN_DATABASE_URL": dsn, "BACKUP_DIR": "/b", "EXPECTED_SCHEMA_VERSION": "22"}, "restore-check.sh")
	if err != nil || !strings.Contains(out, "restore-check ok") {
		t.Fatalf("restore-check: %v\n%s", err, out)
	}
	if !strings.Contains(out, "orgs: 3") {
		t.Errorf("the restored copy should hold the three organizations:\n%s", out)
	}
	// The scratch database is gone afterwards.
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	var n int
	if err := c.QueryRow(ctx, `select count(*) from pg_database where datname like 'transform_cp_restore_check_%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("scratch databases left behind: %d (%v)", n, err)
	}
}

func TestACorruptOrTooOldDumpFailsTheCheck(t *testing.T) {
	dsn := seeded(t)
	dir := t.TempDir()
	if out, err := sh(t, dir, map[string]string{"DATABASE_URL": dsn, "BACKUP_DIR": "/b"}, "backup.sh"); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	file := dumps(t, dir)[0]
	env := map[string]string{"ADMIN_DATABASE_URL": dsn, "BACKUP_DIR": "/b"}

	// Demanding a newer schema than the dump has is a failure, not a pass.
	if out, err := sh(t, dir, map[string]string{"ADMIN_DATABASE_URL": dsn, "BACKUP_DIR": "/b", "EXPECTED_SCHEMA_VERSION": "9999"}, "restore-check.sh"); err == nil || !strings.Contains(out, "older than the expected") {
		t.Errorf("an old schema passed: %v\n%s", err, out)
	}

	// A file that changed since it was written no longer matches its checksum.
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := sh(t, dir, env, "restore-check.sh"); err == nil || !strings.Contains(out, "does not match its checksum") {
		t.Errorf("a changed dump passed: %v\n%s", err, out)
	}

	// Without a checksum, a truncated dump still fails to restore.
	if err := os.Remove(file + ".sha256"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b[:len(b)/3], 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := sh(t, dir, env, "restore-check.sh"); err == nil {
		t.Errorf("a truncated dump passed:\n%s", out)
	}

	// And an empty directory is a failure, not a quiet success.
	if out, err := sh(t, t.TempDir(), env, "restore-check.sh"); err == nil || !strings.Contains(out, "no dump") {
		t.Errorf("no dump at all passed: %v\n%s", err, out)
	}
}

func TestOldDumpsAreRemovedAndOtherFilesAreNot(t *testing.T) {
	dsn := seeded(t)
	dir := t.TempDir()
	old := filepath.Join(dir, "transform-cp-20200101T000000Z.dump")
	keep := filepath.Join(dir, "notes.txt")
	recent := filepath.Join(dir, "transform-cp-29990101T000000Z.dump")
	for _, f := range []string{old, old + ".sha256", keep, recent} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-30 * 24 * time.Hour)
	for _, f := range []string{old, old + ".sha256", keep} {
		if err := os.Chtimes(f, past, past); err != nil {
			t.Fatal(err)
		}
	}
	out, err := sh(t, dir, map[string]string{"DATABASE_URL": dsn, "BACKUP_DIR": "/b", "KEEP_DAYS": "14"}, "backup.sh")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("a dump older than KEEP_DAYS survived")
	}
	if _, err := os.Stat(old + ".sha256"); err == nil {
		t.Error("the old dump's checksum survived it")
	}
	for _, f := range []string{keep, recent} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s was removed: only old dumps of ours may be", filepath.Base(f))
		}
	}
}

func TestRestoreRefusesADatabaseThatIsNotEmptyAndChecksTheTarget(t *testing.T) {
	dsn := seeded(t)
	dir := t.TempDir()
	if out, err := sh(t, dir, map[string]string{"DATABASE_URL": dsn, "BACKUP_DIR": "/b"}, "backup.sh"); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	file := "/b/" + filepath.Base(dumps(t, dir)[0])

	// The database the dump came from is full: restoring over it must be refused.
	out, err := sh(t, dir, map[string]string{"TARGET_DATABASE_URL": dsn}, "restore.sh", file)
	if err == nil || !strings.Contains(out, "already has") {
		t.Fatalf("restored over a live database: %v\n%s", err, out)
	}

	// An empty one takes it, with the data.
	fresh := support.Database(t)
	out, err = sh(t, dir, map[string]string{"TARGET_DATABASE_URL": fresh}, "restore.sh", file)
	if err != nil || !strings.Contains(out, "restore ok") {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	var orgs int
	if err := c.QueryRow(ctx, `select count(*) from orgs`).Scan(&orgs); err != nil || orgs != 3 {
		t.Errorf("orgs after restore: %d (%v)", orgs, err)
	}
}
