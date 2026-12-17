package cli_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"transform-deploy/cli/tests/support"
)

func TestTheSettingsDirectoryIsPrivateAndADamagedFileIsReported(t *testing.T) {
	cp := support.NewControlPlane(t, nil)
	meHandler(cp)
	r := support.NewRig(t)
	dir := filepath.Join(t.TempDir(), "nested", "transform")
	r.Vars["TRANSFORM_CONFIG_DIR"] = dir
	r.Stdin("tr_key\n")
	if code, _, e := r.Run("login", "--server", cp.URL, "--with-token"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("%v %v", st, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "credentials.json" {
		t.Fatalf("temporary files were left behind: %v", entries)
	}

	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, e := r.Run("whoami", "--server", cp.URL)
	if code != 1 || !strings.Contains(e, "is damaged") || !strings.Contains(e, "sign in again") {
		t.Fatalf("%d %s", code, e)
	}
	// The XDG location is used when nothing else is set.
	delete(r.Vars, "TRANSFORM_CONFIG_DIR")
	xdg := t.TempDir()
	r.Vars["XDG_CONFIG_HOME"] = xdg
	r.Stdin("tr_key\n")
	if code, _, e := r.Run("login", "--server", cp.URL, "--with-token"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if _, err := os.Stat(filepath.Join(xdg, "transform", "credentials.json")); err != nil {
		t.Fatal(err)
	}
}

func TestUsageErrorsExitWithTwo(t *testing.T) {
	r := support.NewRig(t)
	for _, args := range [][]string{
		{"deploys", "a", "b"}, {"rollback"}, {"logs"}, {"env"}, {"env", "set", "api"}, {"link", "a/b/c"}, {"whoami", "extra"},
		{"status", "extra"}, {"hosts", "disable"}, {"domains", "add", "api"}, {"login", "extra"},
	} {
		if code, _, e := r.Run(args...); code != 2 || !strings.Contains(e, "usage") {
			t.Errorf("%v: %d %s", args, code, e)
		}
	}
	_, out, _ := r.Run("--help")
	mustContain(t, "help", out, "login", "deploy", "rollback", "logs", "env list|set|unset", "TRANSFORM_TOKEN")
}

func TestWithoutALoginTheCommandSaysHowToSignIn(t *testing.T) {
	r := support.NewRig(t)
	if code, _, e := r.Run("whoami"); code != 1 || !strings.Contains(e, "transform login --server") {
		t.Fatalf("%d %s", code, e)
	}
	r.Vars["TRANSFORM_SERVER"] = "http://127.0.0.1:1"
	if code, _, e := r.Run("whoami"); code != 1 || !strings.Contains(e, "not signed in") {
		t.Fatalf("%d %s", code, e)
	}
	r.Vars["TRANSFORM_TOKEN"] = "x"
	if code, _, e := r.Run("whoami"); code != 1 || !strings.Contains(e, "cannot reach http://127.0.0.1:1") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestATokenIsNeverSentToAnotherHostByARedirect(t *testing.T) {
	other := support.NewControlPlane(t, nil)
	other.JSON("GET /api/v1/me", 200, map[string]any{"user": map[string]any{"username": "mallory"}, "orgs": []any{}})
	cp := support.NewControlPlane(t, nil)
	cp.Mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/v1/me", http.StatusFound)
	})
	r := support.NewRig(t)
	r.Vars["TRANSFORM_TOKEN"] = "tr_key"
	r.Vars["TRANSFORM_SERVER"] = cp.URL
	if code, _, _ := r.Run("whoami"); code != 1 {
		t.Fatalf("a redirect to another host was followed (%d)", code)
	}
	if got := other.Requests("GET", "/api/v1/me"); len(got) != 0 {
		t.Fatalf("the other host received %v", got)
	}
}

func TestTerminalControlSequencesInOutputAreRemoved(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/env", 200, map[string]any{"version": 1, "vars": []any{
		map[string]any{"key": "A", "secret": false, "value": "x\x1b]0;owned\x07y\x1b[31mred\x9b\x07", "updated_at": time.Now().UTC().Format(time.RFC3339)}}})
	_, _, _ = r.Run("link")
	_, out, _ := r.Run("env", "list", "api")
	mustNotContain(t, "env list", out, "\x1b", "owned", "\x07", "[31m", "\u009b")
	mustContain(t, "env list", out, "xyred")
}
