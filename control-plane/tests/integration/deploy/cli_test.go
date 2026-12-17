package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// The `transform` command is its own module (../cli). These tests build it and run the real binary
// against a real control plane, so they check the two agree about the API.

func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "transform")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/transform") //nolint:noctx,gosec // building the sibling module for this test
	cmd.Dir = "../../../../cli"
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the CLI: %v\n%s", err, out)
	}
	return bin
}

// cliRig runs the binary in a git checkout of acme/shop with its own settings directory.
type cliRig struct {
	t      *testing.T
	bin    string
	dir    string
	config string
	env    []string
}

func newCLIRig(t *testing.T, w *world, token string) *cliRig {
	t.Helper()
	r := &cliRig{t: t, bin: buildCLI(t), dir: t.TempDir(), config: t.TempDir()}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:acme/shop.git"}} {
		c := exec.Command("git", args...) //nolint:noctx,gosec // fixed arguments
		c.Dir = r.dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	r.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TRANSFORM_CONFIG_DIR=" + r.config, "TRANSFORM_SERVER=" + w.app.URL}
	if token != "" {
		r.env = append(r.env, "TRANSFORM_TOKEN="+token)
	}
	return r
}

type proc struct {
	cmd    *exec.Cmd
	out    *safeBuf
	errb   *safeBuf
	done   chan struct{}
	exited int
}

func (r *cliRig) start(stdin string, args ...string) *proc {
	r.t.Helper()
	p := &proc{out: &safeBuf{}, errb: &safeBuf{}, done: make(chan struct{})}
	p.cmd = exec.Command(r.bin, args...) //nolint:noctx,gosec // the binary this test built
	p.cmd.Dir, p.cmd.Env = r.dir, r.env
	p.cmd.Stdin = strings.NewReader(stdin)
	p.cmd.Stdout, p.cmd.Stderr = p.out, p.errb
	if err := p.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	go func() {
		err := p.cmd.Wait()
		p.exited = 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			p.exited = ee.ExitCode()
		}
		close(p.done)
	}()
	r.t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p
}

func (p *proc) wait(t *testing.T, d time.Duration) (code int, stdout, stderr string) {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(d):
		_ = p.cmd.Process.Kill()
		t.Fatalf("the command did not finish\nstdout: %s\nstderr: %s", p.out, p.errb)
	}
	return p.exited, p.out.String(), p.errb.String()
}

func (r *cliRig) run(args ...string) (code int, out, errOut string) {
	r.t.Helper()
	return r.start("", args...).wait(r.t, 60*time.Second)
}

func (r *cliRig) runIn(stdin string, args ...string) (code int, out, errOut string) {
	r.t.Helper()
	return r.start(stdin, args...).wait(r.t, 60*time.Second)
}

func mustHave(t *testing.T, what, got string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(got, s) {
			t.Errorf("%s lacks %q:\n%s", what, s, got)
		}
	}
}

func TestTheCommandDrivesARealControlPlane(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", "apps.example.test"))
	dns := &txtDNS{}
	w.app.App.API.TXT = dns
	h := w.addHost("host-1", capacity(8, 16384))
	c := newCLIRig(t, w, w.owner.Token)

	if code, out, e := c.run("whoami"); code != 0 || !strings.Contains(out, "alice") || !strings.Contains(out, "acme") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, e := c.run("link"); code != 0 || !strings.Contains(out, "Linked to acme/shop (organization acme)") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := c.run("status"); code != 0 || !strings.Contains(out, "No services yet") {
		t.Fatalf("%d %s", code, out)
	}

	// A first push creates the services; the secret the api needs is set through the command, from standard input.
	_, _ = w.pushHead(zero)
	if code, out, e := c.runIn("postgres://app:s3cr3t-pw@db.internal/app\n", "env", "set", "api", "DATABASE_URL", "--secret"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	} else if strings.Contains(out+e, "s3cr3t-pw") {
		t.Fatal("a secret was echoed")
	}
	w.finishBuild(w.lastBuild("api").ID)
	first := h.next()
	h.succeed(first)
	w.settled()
	firstSHA := w.src.Head()
	firstDep := w.lastDeployment("api")

	code, out, e := c.run("status", "--env", "production")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "status", out, "api", "succeeded", firstSHA[:7], "api-acme.apps.example.test", "web", "worker")

	_, out, _ = c.run("env", "list", "api")
	mustHave(t, "env list", out, "DATABASE_URL", "(secret)")
	if strings.Contains(out, "s3cr3t-pw") {
		t.Fatal("a secret value was listed")
	}

	// Deploy: a new commit, resolved and followed by the command until the host reports success.
	w.src.Write("services/api/main.go", "package main // v2\n")
	secondSHA := w.src.Commit("v2")
	w.repo.Sync() // GitHub now has the commit
	deploy := c.start("", "deploy", "api")
	eventually(t, 60*time.Second, "the new api build", func() bool {
		bs := w.buildsOf("api")
		return len(bs) == 2
	})
	w.finishBuild(w.lastBuild("api").ID)
	second := h.next()
	if second.GetDeployContainer() == nil || second.RequestId == first.RequestId {
		t.Fatalf("%v", second)
	}
	h.succeed(second)
	code, out, e = deploy.wait(t, 60*time.Second)
	if code != 0 {
		t.Fatalf("deploy: %d\n%s\n%s", code, out, e)
	}
	mustHave(t, "deploy", out, "Deploying "+secondSHA[:7]+" of acme/shop to production", "api", "build", "api: deployed", "api is at")

	// The history, newest first, then a rollback to the build that ran before.
	_, out, _ = c.run("deploys", "api", "--json")
	var ds []struct {
		ID, Status, Trigger string
		Service             string `json:"service"`
	}
	if err := json.Unmarshal([]byte(out), &ds); err != nil || len(ds) != 2 || ds[0].Status != "succeeded" || ds[1].ID != firstDep.ID.String() || ds[0].Service != "api" {
		t.Fatalf("%v %s", err, out)
	}
	rollback := c.start("", "rollback", "api")
	eventually(t, 30*time.Second, "the rollback deployment", func() bool { return len(w.deployments("api")) == 3 })
	h.succeed(h.next())
	code, out, e = rollback.wait(t, 60*time.Second)
	if code != 0 || !strings.Contains(out, "Rolling api (production) back to "+firstSHA[:7]) || !strings.Contains(out, "Rollback succeeded") {
		t.Fatalf("%d\n%s\n%s", code, out, e)
	}
	if last := w.lastDeployment("api"); last.Trigger != "rollback" || last.BuildID != firstDep.BuildID {
		t.Fatalf("%+v", last)
	}
	if code, out, _ := c.run("status"); code != 0 || !strings.Contains(out, firstSHA[:7]) {
		t.Fatalf("%d %s", code, out)
	}

	// Logs come from the host's agent.
	logs := c.start("", "logs", "api", "-f", "--tail", "20")
	cmd := h.next()
	if sl := cmd.GetStreamLogs(); sl == nil || !sl.Follow || sl.Tail != 20 {
		t.Fatalf("%v", cmd)
	}
	h.Agent.Reply(cmd.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDOUT, Data: []byte("listening on 8000\n"), TsUnixNanos: time.Now().UnixNano()})
	h.Agent.Reply(cmd.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDERR, Data: []byte("slow query\x1b[2J\n"), TsUnixNanos: time.Now().UnixNano()})
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "log stream ended"})
	code, out, e = logs.wait(t, 30*time.Second)
	if code != 0 || out != "listening on 8000\n" || e != "slow query\n" {
		t.Fatalf("%d %q %q", code, out, e)
	}

	// A variable that is not secret is shown, and changing it redeploys the running service.
	if code, out, e := c.run("env", "set", "api", "LOG_LEVEL=debug"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	h.succeed(h.next())
	w.settled()
	if code, out, _ := c.run("env", "list", "api"); code != 0 || !strings.Contains(out, "LOG_LEVEL") || !strings.Contains(out, "debug") {
		t.Fatalf("%d %s", code, out)
	}

	// Custom domains: DNS instructions, a failed check, then verified.
	code, out, e = c.run("domains", "add", "api", "app.customer.example.org")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "domains add", out, "_transform-challenge.app.customer.example.org", "transform-verify=", "edge.apps.example.test")
	if code, _, e := c.run("domains", "verify", "api", "app.customer.example.org"); code != 1 || !strings.Contains(e, "no TXT record") {
		t.Fatalf("%d %s", code, e)
	}
	var token string
	for _, l := range strings.Fields(out) {
		if strings.HasPrefix(l, "transform-verify=") {
			token = l
		}
	}
	dns.set("_transform-challenge.app.customer.example.org", token)
	if code, out, e := c.run("domains", "verify", "api", "app.customer.example.org"); code != 0 || !strings.Contains(out, "is verified") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := c.run("domains", "remove", "api", "app.customer.example.org"); code != 0 || !strings.Contains(out, "Removed") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestWhatThePermissionsOfTheSignedInUserAllow(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()

	viewer := newCLIRig(t, w, w.viewer.Token)
	if code, out, e := viewer.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := viewer.run("status"); code != 0 || !strings.Contains(out, "api") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, e := viewer.runIn("x\n", "env", "set", "api", "A", "--secret"); code != 1 || e == "" {
		t.Fatalf("a viewer changed variables: %d %s", code, e)
	}
	if code, _, e := viewer.run("deploy", "--wait=false"); code != 1 || e == "" {
		t.Fatalf("a viewer deployed: %d %s", code, e)
	}
	if code, _, e := viewer.run("hosts"); code != 1 || e == "" {
		t.Fatalf("a viewer listed hosts: %d %s", code, e)
	}

	// Somebody who is in no organization gets no hint that the project exists.
	out := newCLIRig(t, w, w.outsider.Token)
	code, o, e := out.run("link", "acme/shop")
	if code != 1 || strings.Contains(o+e, "acme/shop is connected") {
		t.Fatalf("%d %s %s", code, o, e)
	}
	// And a bad token is told so.
	bad := newCLIRig(t, w, "not-a-token")
	if code, _, e := bad.run("whoami"); code != 1 || !strings.Contains(e, "transform login") {
		t.Fatalf("%d %s", code, e)
	}
}

// Signing in for real: the browser step is played by this test, which opens the address the command
// prints, and the identity provider is the fake one the control plane is configured with.
func TestSigningInThroughTheBrowserFlowAndRefreshing(t *testing.T) {
	w := newWorld(t)
	c := newCLIRig(t, w, "")
	w.app.IDP.LoginAs("sub-alice")

	p := c.start("", "login", "--no-browser")
	var authURL string
	deadline := time.Now().Add(30 * time.Second)
	for authURL == "" && time.Now().Before(deadline) {
		for _, l := range strings.Split(p.errb.String(), "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "http") {
				authURL = l
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if authURL == "" {
		t.Fatalf("no address printed:\n%s", p.errb)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, authURL, nil)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	code, out, e := p.wait(t, 30*time.Second)
	if code != 0 || !strings.Contains(out, "Signed in to "+w.app.URL+" as alice") {
		t.Fatalf("%d\n%s\n%s", code, out, e)
	}
	if n := len(w.app.IDP.Registered()); n != 1 {
		t.Fatalf("%d registrations", n)
	}
	st, err := os.Stat(filepath.Join(c.config, "credentials.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}

	// The stored sign-in works, and survives the access token expiring: it is refreshed.
	if code, out, e := c.run("whoami"); code != 0 || !strings.Contains(out, "alice") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	path := filepath.Join(c.config, "credentials.json")
	raw, _ := os.ReadFile(path)
	var f map[string]any
	must(t, json.Unmarshal(raw, &f))
	ent := f["servers"].(map[string]any)[w.app.URL].(map[string]any)
	oldAccess := ent["access_token"]
	ent["expires_at"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	ent["access_token"] = "an-expired-token"
	raw, _ = json.Marshal(f)
	must(t, os.WriteFile(path, raw, 0o600))
	if code, out, e := c.run("whoami"); code != 0 || !strings.Contains(out, "alice") {
		t.Fatalf("after expiry: %d %s %s", code, out, e)
	}
	raw, _ = os.ReadFile(path)
	must(t, json.Unmarshal(raw, &f))
	ent = f["servers"].(map[string]any)[w.app.URL].(map[string]any)
	if ent["access_token"] == "an-expired-token" || ent["access_token"] == oldAccess {
		t.Fatal("the new token was not kept")
	}
	if code, out, _ := c.run("logout"); code != 0 || !strings.Contains(out, "Signed out") {
		t.Fatalf("%d %s", code, out)
	}
}

// safeBuf is a buffer a running process writes to while the test reads it.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
