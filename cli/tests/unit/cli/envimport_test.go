package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const envPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/env"

func envVar(key string, secret bool, value string) map[string]any {
	m := map[string]any{"key": key, "secret": secret, "updated_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}
	if !secret {
		m["value"] = value
	}
	return m
}

func existingEnv(cp interface{ JSON(string, int, any) }) {
	cp.JSON("GET "+envPath, 200, map[string]any{"version": 4, "deployed_version": 4, "vars": []any{
		envVar("LOG_LEVEL", false, "info"), envVar("SAME", false, "same"), envVar("DATABASE_URL", true, ""), envVar("OLD_FLAG", false, "1"),
	}})
	cp.JSON("PATCH "+envPath, 200, map[string]any{"version": 5, "vars": []any{}})
}

type patched struct {
	Set []struct {
		Key, Value string
		Secret     bool
	}
	Unset []string
}

func TestEnvImportShowsWhatChangesAndAppliesItInOneRequest(t *testing.T) {
	r, cp := shop(t)
	existingEnv(cp)
	_, _, _ = r.Run("link")
	file := filepath.Join(r.Repo.Dir, ".env.production")
	if err := os.WriteFile(file, []byte("LOG_LEVEL=debug\nSAME=same\nNEW_ONE=\"hello world\"\nDATABASE_URL=postgres://u:newpw@db/app\nAPI_TOKEN=tok-123\nAPP_SECRET=s3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, e := r.Run("env", "import", "api", ".env.production", "--secret", "APP_SECRET", "--yes")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "import", out, "api (production)", `+ NEW_ONE = "hello world"`, `~ LOG_LEVEL: "info" -> "debug"`,
		"~ DATABASE_URL = (secret) written again", "+ APP_SECRET = (secret)", "+ API_TOKEN = (hidden here", "= 1 unchanged",
		"1 variable(s) that are not in the file are kept (--prune removes them)", "API_TOKEN look like secrets", "--secret NAME", "Imported into api (production): 5 set, 0 removed")
	// A secret's value is nowhere in what was printed, and a plain value that is not a change is not sent.
	mustNotContain(t, "import", out+e, "newpw", "tok-123", "s3\n", "postgres://")
	reqs := cp.Requests("PATCH", envPath)
	if len(reqs) != 1 {
		t.Fatalf("%d requests: one import is one version bump", len(reqs))
	}
	var sent patched
	if err := json.Unmarshal([]byte(reqs[0].Body), &sent); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	secret := map[string]bool{}
	for _, s := range sent.Set {
		got[s.Key], secret[s.Key] = s.Value, s.Secret
	}
	if len(got) != 5 || got["LOG_LEVEL"] != "debug" || got["NEW_ONE"] != "hello world" || got["DATABASE_URL"] != "postgres://u:newpw@db/app" || got["APP_SECRET"] != "s3" {
		t.Fatalf("%v", got)
	}
	if _, sentSame := got["SAME"]; sentSame {
		t.Fatal("a value that did not change was sent again")
	}
	if !secret["DATABASE_URL"] || !secret["APP_SECRET"] || secret["LOG_LEVEL"] || secret["API_TOKEN"] {
		t.Fatalf("a secret must stay one, and only what was asked becomes one: %v", secret)
	}
	if len(sent.Unset) != 0 {
		t.Fatalf("%v", sent.Unset)
	}
}

func TestEnvImportPrunesOnlyWhenAskedAndDryRunChangesNothing(t *testing.T) {
	r, cp := shop(t)
	existingEnv(cp)
	_, _, _ = r.Run("link")
	r.Stdin("LOG_LEVEL=info\nSAME=same\n")
	code, out, e := r.Run("env", "import", "api", "-", "--prune", "--dry-run")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "dry run", out, "- DATABASE_URL (removed)", "- OLD_FLAG (removed)", "= 2 unchanged", "This was a dry run: nothing was changed.")
	if n := len(cp.Requests("PATCH", envPath)); n != 0 {
		t.Fatalf("a dry run sent %d requests", n)
	}
	// Without a terminal and without --yes it will not guess.
	r.Stdin("LOG_LEVEL=info\nNEW=1\n")
	code, _, e = r.Run("env", "import", "api", "-", "--prune")
	if code != 1 || !strings.Contains(e, "--yes") || len(cp.Requests("PATCH", envPath)) != 0 {
		t.Fatalf("%d %s", code, e)
	}
	r.Stdin("LOG_LEVEL=info\nNEW=1\n")
	code, out, e = r.Run("env", "import", "api", "-", "--prune", "--yes")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	var sent patched
	_ = json.Unmarshal([]byte(cp.Requests("PATCH", envPath)[0].Body), &sent)
	if strings.Join(sent.Unset, ",") != "DATABASE_URL,OLD_FLAG,SAME" || len(sent.Set) != 1 || sent.Set[0].Key != "NEW" {
		t.Fatalf("%+v", sent)
	}
	mustContain(t, "prune", out, "1 set, 3 removed")
}

func TestEnvImportSaysWhenThereIsNothingToChange(t *testing.T) {
	r, cp := shop(t)
	existingEnv(cp)
	_, _, _ = r.Run("link")
	r.Stdin("LOG_LEVEL=info\nSAME=same\n")
	code, out, _ := r.Run("env", "import", "api", "-")
	if code != 0 || !strings.Contains(out, "Nothing to change.") || len(cp.Requests("PATCH", envPath)) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	r.Stdin("LOG_LEVEL=debug\n")
	code, out, _ = r.Run("env", "import", "api", "-", "--dry-run", "--json")
	var got struct {
		Applied bool
		Changed []string
	}
	if json.Unmarshal([]byte(out), &got) != nil || code != 0 || got.Applied || len(got.Changed) != 1 || got.Changed[0] != "LOG_LEVEL" {
		t.Fatalf("%d %s", code, out)
	}
}

func TestEnvImportRefusesAFileThatCannotBeRightBeforeAskingTheServer(t *testing.T) {
	r, cp := shop(t)
	existingEnv(cp)
	_, _, _ = r.Run("link")
	cases := []struct{ name, file, args, want string }{
		{"a syntax error", "A=1\nbroken line\n", "", "line 2: expected KEY=VALUE"},
		{"a platform name", "PORT=80\nTRANSFORM_X=1\nOK=1\n", "", "PORT, TRANSFORM_X are set by the platform"},
		{"nothing in it", "# only a comment\n", "", "has no variables"},
		{"a secret that is not there", "A=1\n", "--secret=B", "there is no B in the file"},
	}
	for _, c := range cases {
		r.Stdin(c.file)
		args := []string{"env", "import", "api", "-", "--yes"}
		if c.args != "" {
			args = append(args, c.args)
		}
		code, _, e := r.Run(args...)
		if code != 1 || !strings.Contains(e, c.want) {
			t.Errorf("%s: %d %s", c.name, code, e)
		}
	}
	if code, _, e := r.Run("env", "import", "api", "does-not-exist.env", "--yes"); code != 1 || !strings.Contains(e, "cannot read does-not-exist.env") {
		t.Errorf("%d %s", code, e)
	}
	for _, args := range [][]string{{"env", "import"}, {"env", "import", "api"}, {"env", "import", "api", "a", "b"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	if n := len(cp.Requests("PATCH", envPath)); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
	// The cap on variables is checked against what is already there.
	var many strings.Builder
	for i := range 199 {
		many.WriteString("K" + strings.Repeat("X", 1) + string(rune('A'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676)) + "=1\n")
	}
	r.Stdin(many.String())
	if code, _, e := r.Run("env", "import", "api", "-", "--yes"); code != 1 || !strings.Contains(e, "at most 200") {
		t.Errorf("%d %s", code, e)
	}
}

func TestEnvListSaysWhenTheRunningServiceHasOlderValues(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+envPath, 200, map[string]any{"version": 6, "deployed_version": 4, "vars": []any{envVar("A", false, "1")}})
	_, _, _ = r.Run("link")
	_, out, _ := r.Run("env", "list", "api")
	mustContain(t, "env list", out, "older version of these variables (it has 4, these are 6)")
	r2, cp2 := shop(t)
	cp2.JSON("GET "+envPath, 200, map[string]any{"version": 6, "deployed_version": 6, "vars": []any{envVar("A", false, "1")}})
	_, _, _ = r2.Run("link")
	_, out, _ = r2.Run("env", "list", "api")
	mustNotContain(t, "env list", out, "older version")
}
