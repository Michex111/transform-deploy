package gitmirror_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/tests/support"
)

func newMirror(t *testing.T) *gitmirror.Mirror {
	t.Helper()
	return &gitmirror.Mirror{Root: t.TempDir(), AllowFileProtocol: true}
}

// missingObjects lists objects the mirror knows about but does not hold (blobs).
func missingObjects(t *testing.T, dir string) map[string]bool {
	t.Helper()
	cmd := exec.CommandContext(ctx(t), "git", "-C", dir, "rev-list", "--objects", "--all", "--missing=print")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rev-list: %v", err)
	}
	missing := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "?") {
			missing[strings.TrimPrefix(line, "?")] = true
		}
	}
	return missing
}

func TestMirrorIsBloblessAndFetchesOnlyWhatIsRead(t *testing.T) {
	src := support.NewMonorepo(t)
	head := src.Head()
	m := newMirror(t)

	r, err := m.Open(ctx(t), "github/42", src.Dir, gitmirror.Auth{}, head)
	if err != nil {
		t.Fatal(err)
	}

	// Trees are enough to list every file, with blob ids.
	entries := tree(t, r, head)
	if len(entries) < 10 {
		t.Fatalf("only %d entries", len(entries))
	}
	specOID := entries["transform.yaml"].OID

	// But no file contents were downloaded.
	missing := missingObjects(t, r.Dir())
	if len(missing) < 10 {
		t.Fatalf("mirror holds blobs: only %d objects missing", len(missing))
	}
	if !missing[specOID] {
		t.Fatalf("transform.yaml blob should be absent before it is read")
	}

	// Reading transform.yaml fetches exactly that blob.
	data, err := r.Show(ctx(t), head, "transform.yaml", 1<<20)
	if err != nil || !strings.HasPrefix(string(data), "version: 1") {
		t.Fatalf("Show = %q, %v", data, err)
	}
	after := missingObjects(t, r.Dir())
	if after[specOID] {
		t.Error("transform.yaml blob is still missing after Show")
	}
	if len(after) != len(missing)-1 {
		t.Errorf("Show fetched %d blobs, want 1", len(missing)-len(after))
	}
}

func TestMirrorKeepsFetchedCommitsAndFetchesOnlyNewOnes(t *testing.T) {
	src := support.NewMonorepo(t)
	first := src.Head()
	m := newMirror(t)
	if _, err := m.Open(ctx(t), "github/7", src.Dir, gitmirror.Auth{}, first); err != nil {
		t.Fatal(err)
	}

	src.Write("services/api/main.go", "package main // v2\n")
	second := src.Commit("two")
	r, err := m.Open(ctx(t), "github/7", src.Dir, gitmirror.Auth{}, first, second)
	if err != nil {
		t.Fatal(err)
	}
	if got := changes(t, r, first, second); len(got) != 1 || got[0] != "M services/api/main.go" {
		t.Errorf("changes = %v", got)
	}

	// With the remote gone, commits already mirrored still open: nothing is refetched.
	if err := os.RemoveAll(src.Dir); err != nil {
		t.Fatal(err)
	}
	r, err = m.Open(ctx(t), "github/7", src.Dir, gitmirror.Auth{}, first, second)
	if err != nil {
		t.Fatalf("reopen without remote: %v", err)
	}
	if !r.HasCommit(ctx(t), first) || !r.HasCommit(ctx(t), second) {
		t.Error("commits vanished from the mirror")
	}
}

func TestMirrorSurvivesAForcePush(t *testing.T) {
	src := support.NewMonorepo(t)
	original := src.Head()
	src.Write("services/api/main.go", "package main // doomed\n")
	doomed := src.Commit("doomed")
	m := newMirror(t)
	if _, err := m.Open(ctx(t), "github/9", src.Dir, gitmirror.Auth{}, doomed); err != nil {
		t.Fatal(err)
	}

	// The branch is rewound and replaced; the old commit is no longer reachable upstream.
	src.ResetHard(original)
	src.Write("services/api/main.go", "package main // replacement\n")
	replacement := src.Commit("replacement")
	r, err := m.Open(ctx(t), "github/9", src.Dir, gitmirror.Auth{}, replacement)
	if err != nil {
		t.Fatal(err)
	}
	// The mirror still has the old commit, so the diff across the force push works.
	if got := changes(t, r, doomed, replacement); len(got) != 1 || got[0] != "M services/api/main.go" {
		t.Errorf("changes across force push = %v", got)
	}
}

func TestMirrorReportsACommitTheRemoteLacks(t *testing.T) {
	src := support.NewMonorepo(t)
	m := newMirror(t)
	_, err := m.Open(ctx(t), "github/1", src.Dir, gitmirror.Auth{}, strings.Repeat("ab", 20))
	if !errors.Is(err, gitmirror.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMirrorConcurrentOpensAreSafe(t *testing.T) {
	src := support.NewMonorepo(t)
	head := src.Head()
	m := newMirror(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := m.Open(ctx(t), "github/5", src.Dir, gitmirror.Auth{}, head)
			if err == nil {
				_, err = r.ListTree(ctx(t), head)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestMirrorRejectsUnsafeInput(t *testing.T) {
	m := &gitmirror.Mirror{Root: t.TempDir()}
	sha := strings.Repeat("a", 40)
	for _, url := range []string{
		"", "-oProxyCommand=id", "ext::sh -c id", "file:///etc", "/etc", "http://example.com/r.git",
		"https://example.com/r .git", "ssh://git@example.com/r.git", "git://example.com/r.git",
	} {
		if _, err := m.Open(ctx(t), "github/1", url, gitmirror.Auth{}, sha); err == nil {
			t.Errorf("clone URL %q accepted", url)
		}
	}
	for _, key := range []string{"", "../x", "/abs", "a b", "a/../b", "a//b", "-x", strings.Repeat("a", 300)} {
		if _, err := m.Open(ctx(t), key, "https://example.com/r.git", gitmirror.Auth{}, sha); err == nil {
			t.Errorf("key %q accepted", key)
		}
	}
	for _, bad := range []string{"abc123", strings.ToUpper(sha), "main", "HEAD", "-p", sha + "0"} {
		if _, err := m.Open(ctx(t), "github/1", "https://example.com/r.git", gitmirror.Auth{}, bad); err == nil {
			t.Errorf("commit id %q accepted", bad)
		}
	}
}

func TestCredentialsInTheURLAreRefusedAndNeverEchoed(t *testing.T) {
	m := &gitmirror.Mirror{Root: t.TempDir()}
	_, err := m.Open(ctx(t), "github/1", "https://user:hunter2-password@example.com/r.git", gitmirror.Auth{}, strings.Repeat("a", 40))
	if err == nil {
		t.Fatal("accepted a URL with embedded credentials")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error leaks the password: %v", err)
	}
}

// A stand-in for git that records how it was called, so we can see exactly what
// reaches argv and the environment.
func stubGit(t *testing.T, sha string) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "calls.log")
	mark := filepath.Join(dir, "fetched")
	script := `#!/bin/sh
echo "ARGS: $*" >> ` + log + `
echo "TOKEN_ENV: ${CP_GIT_TOKEN-unset}" >> ` + log + `
case " $* " in *" fetch "*) touch ` + mark + ` ;; esac
case " $* " in
  *" rev-parse "*) if [ -f ` + mark + ` ]; then echo ` + sha + `; exit 0; else exit 1; fi ;;
esac
exit 0
`
	bin = filepath.Join(dir, "git")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func calls(t *testing.T, log string) (args, tokens []string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		switch {
		case strings.HasPrefix(line, "ARGS: "):
			args = append(args, strings.TrimPrefix(line, "ARGS: "))
		case strings.HasPrefix(line, "TOKEN_ENV: "):
			tokens = append(tokens, strings.TrimPrefix(line, "TOKEN_ENV: "))
		}
	}
	return args, tokens
}

func TestTokenReachesGitOnlyThroughTheEnvironment(t *testing.T) {
	const token = "ghs_SuperSecretInstallationToken"
	sha := strings.Repeat("c", 40)
	bin, log := stubGit(t, sha)
	m := &gitmirror.Mirror{Root: t.TempDir(), GitBin: bin}

	if _, err := m.Open(ctx(t), "github/1", "https://github.com/acme/app.git", gitmirror.Auth{Token: token}, sha); err != nil {
		t.Fatal(err)
	}
	args, tokens := calls(t, log)
	if len(args) == 0 {
		t.Fatal("stub git was never called")
	}

	fetched := false
	for i, a := range args {
		if strings.Contains(a, token) {
			t.Errorf("token appears in argv: %s", a)
		}
		if !strings.Contains(" "+a+" ", " fetch ") {
			continue
		}
		fetched = true
		if tokens[i] != token {
			t.Errorf("fetch did not receive the token in its environment (got %q)", tokens[i])
		}
		for _, want := range []string{
			"credential.helper=!f()", "protocol.allow=never", "protocol.https.allow=always",
			"--filter=blob:none", "+" + sha + ":refs/cp/" + sha, "--no-tags",
		} {
			if !strings.Contains(a, want) {
				t.Errorf("fetch args missing %q:\n%s", want, a)
			}
		}
		if strings.Contains(a, "protocol.file.allow") {
			t.Errorf("file protocol enabled in production configuration:\n%s", a)
		}
	}
	if !fetched {
		t.Error("no fetch call recorded")
	}
}

func TestNoTokenMeansNoCredentialHelper(t *testing.T) {
	sha := strings.Repeat("d", 40)
	bin, log := stubGit(t, sha)
	m := &gitmirror.Mirror{Root: t.TempDir(), GitBin: bin}
	if _, err := m.Open(ctx(t), "github/2", "https://github.com/acme/public.git", gitmirror.Auth{}, sha); err != nil {
		t.Fatal(err)
	}
	args, tokens := calls(t, log)
	for i, a := range args {
		if strings.Contains(a, "credential.helper=!") {
			t.Errorf("credential helper configured without a token: %s", a)
		}
		if tokens[i] != "unset" {
			t.Errorf("CP_GIT_TOKEN set without a token: %q", tokens[i])
		}
	}
}
