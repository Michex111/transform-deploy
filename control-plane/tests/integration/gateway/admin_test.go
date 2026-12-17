package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeagent"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

func TestCLIEnrollsAHostEndToEnd(t *testing.T) {
	dir := t.TempDir() + "/ca"
	var out, errb bytes.Buffer
	if rc := cpadmin.CA([]string{"init", "--dir", dir, "--server-name", "cp.example.com", "--server-name", "10.1.2.3"}, &out, &errb); rc != 0 {
		t.Fatalf("ca init: %d %s", rc, errb.String())
	}
	for f, mode := range map[string]os.FileMode{pki.CAKeyFile: 0o600, pki.ServerKeyFile: 0o600, pki.CACertFile: 0o644, pki.ServerCertFile: 0o644} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Mode().Perm() != mode {
			t.Fatalf("%s: %v %v", f, st, err)
		}
	}
	// Never replace a CA.
	errb.Reset()
	if rc := cpadmin.CA([]string{"init", "--dir", dir, "--server-name", "x"}, &out, &errb); rc == 0 || !strings.Contains(errb.String(), "refusing") {
		t.Fatalf("second init: %d %s", rc, errb.String())
	}
	if rc := cpadmin.CA([]string{"init", "--dir", t.TempDir() + "/x"}, &out, &errb); rc != 2 {
		t.Fatalf("missing server name: %d", rc)
	}

	r := newRig(t)
	env := map[string]string{"CP_DATABASE_URL": r.app.DSN, "CP_AGENT_CA_DIR": dir}
	getenv := func(k string) string { return env[k] }
	ctx := context.Background()
	run := func(args ...string) (int, string, string) {
		out.Reset()
		errb.Reset()
		rc := cpadmin.Hosts(ctx, args, getenv, &out, &errb)
		return rc, out.String(), errb.String()
	}

	creds := t.TempDir() + "/creds"
	if rc, o, e := run("enroll", "edge-1", "--out", creds, "--label", "region=eu", "--label", "tier=a"); rc != 0 {
		t.Fatalf("enroll: %d %s %s", rc, o, e)
	} else if !strings.Contains(o, "AGENT_ID=edge-1") {
		t.Fatalf("%s", o)
	}
	for f, mode := range map[string]os.FileMode{"agent.key": 0o600, "agent.pem": 0o644, "ca.pem": 0o644} {
		if st, err := os.Stat(filepath.Join(creds, f)); err != nil || st.Mode().Perm() != mode {
			t.Fatalf("%s: %v %v", f, st, err)
		}
	}
	h, err := r.app.Store.GetHostByName(ctx, "edge-1")
	var labels map[string]string
	_ = json.Unmarshal(h.Labels, &labels)
	if err != nil || labels["region"] != "eu" || labels["tier"] != "a" || len(labels) != 2 || h.CertFingerprint == nil || h.Status != "pending" {
		t.Fatalf("%+v %v", h, err)
	}

	// Credentials are never overwritten, and a duplicate host is not created.
	if rc, _, e := run("enroll", "edge-1", "--out", creds); rc == 0 || !strings.Contains(e, "already exists") {
		t.Fatalf("overwrite: %d %s", rc, e)
	}
	if rc, _, e := run("enroll", "edge-1", "--out", t.TempDir()+"/other"); rc == 0 || !strings.Contains(e, "--rotate") {
		t.Fatalf("duplicate: %d %s", rc, e)
	}
	if rc, _, _ := run("enroll", "../bad", "--out", t.TempDir()+"/o"); rc == 0 {
		t.Fatal("a path-like name was enrolled")
	}
	if rc, _, _ := run("enroll", "x", "--out", t.TempDir()+"/o", "--label", "nokey"); rc != 2 {
		t.Fatalf("bad label: %d", rc)
	}

	// Rotation changes the pinned fingerprint.
	before := *h.CertFingerprint
	if rc, _, e := run("enroll", "edge-1", "--rotate", "--out", t.TempDir()+"/rot"); rc != 0 {
		t.Fatalf("rotate: %d %s", rc, e)
	}
	h2, _ := r.app.Store.GetHostByName(ctx, "edge-1")
	if *h2.CertFingerprint == before {
		t.Fatal("rotation kept the old fingerprint")
	}
	if rc, _, _ := run("enroll", "nobody", "--rotate", "--out", t.TempDir()+"/rot"); rc == 0 {
		t.Fatal("rotated a host that does not exist")
	}

	if rc, o, _ := run("list"); rc != 0 || !strings.Contains(o, "edge-1") || !strings.Contains(o, "pending") {
		t.Fatalf("list: %d %s", rc, o)
	}
	if rc, _, _ := run("disable", "edge-1"); rc != 0 {
		t.Fatal("disable")
	}
	if h3, _ := r.app.Store.GetHostByName(ctx, "edge-1"); h3.Status != "disabled" {
		t.Fatalf("%s", h3.Status)
	}
	if rc, _, _ := run("enable", "edge-1"); rc != 0 {
		t.Fatal("enable")
	}
	if h3, _ := r.app.Store.GetHostByName(ctx, "edge-1"); h3.Status != "pending" {
		t.Fatalf("%s", h3.Status)
	}
	if rc, _, _ := run("disable", "ghost"); rc == 0 {
		t.Fatal("disabled a host that does not exist")
	}
	if rc, _, _ := run("bogus"); rc != 2 {
		t.Fatal("unknown subcommand")
	}
}

func TestCLICredentialsActuallyWork(t *testing.T) {
	r := newRig(t)
	env := map[string]string{"CP_DATABASE_URL": r.app.DSN, "CP_AGENT_CA_DIR": r.caDr}
	var out, errb bytes.Buffer
	creds := t.TempDir() + "/creds"
	if rc := cpadmin.Hosts(context.Background(), []string{"enroll", "cli-host", "--out", creds}, func(k string) string { return env[k] }, &out, &errb); rc != 0 {
		t.Fatalf("%s", errb.String())
	}
	read := func(n string) []byte { b, _ := os.ReadFile(filepath.Join(creds, n)); return b }
	a := fakeagent.Dial(t, r.app.AgentAddr(), fakeagent.Creds{CertPEM: read("agent.pem"), KeyPEM: read("agent.key"), CAPEM: read("ca.pem")}, fakeagent.Hello("cli-host"))
	if err := a.WaitAck(); err != nil {
		t.Fatal(err)
	}
}

func TestACAKeyOthersCanReadStopsTheServer(t *testing.T) {
	dir, _ := support.NewAgentCA(t)
	if err := os.Chmod(filepath.Join(dir, pki.CAKeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := pki.Load(dir); err == nil {
		t.Fatal("a world-readable CA key was accepted")
	}
}

// ---------------------------------------------------------------- REST

type admin struct {
	*support.Bearer
	ID uuid.UUID
}

func person(t *testing.T, app *support.App, name string) *admin {
	t.Helper()
	sub := "sub-" + name
	app.IDP.AddUser(fakeoidc.User{Sub: sub, Username: name, Email: name + "@example.test"})
	b := app.Bearer(app.IDP.Access(sub, fakeoidc.Claims{"username": name, "email": name + "@example.test"}))
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	return &admin{Bearer: b}
}

func TestHostAPIIsForPlatformAdminsOnly(t *testing.T) {
	r := newRig(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root, user := person(t, r.app, "root"), person(t, r.app, "pat")
	h := r.enroll("web-1")
	base := "/api/v1/hosts/" + h.Host.ID.String()

	type call struct{ method, path string }
	for _, c := range []call{{"GET", "/api/v1/hosts"}, {"GET", base}, {"POST", base + "/disable"}, {"POST", base + "/enable"}} {
		if got := user.Do(c.method, c.path, nil); got.Status != 403 || got.Code() != "platform_admin_required" {
			t.Errorf("%s %s as a user: %d %s", c.method, c.path, got.Status, got.Body)
		}
		if got := r.app.Anonymous(c.method, c.path, nil); got.Status != 401 {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, got.Status)
		}
	}
	if got := user.Do("GET", "/api/v1/hosts", nil); strings.Contains(got.Body, "web-1") {
		t.Fatal("a non-admin saw a host")
	}

	list := root.Do("GET", "/api/v1/hosts", nil)
	if list.Status != 200 || !strings.Contains(list.Body, `"name":"web-1"`) || !strings.Contains(list.Body, `"status":"pending"`) {
		t.Fatalf("%d %s", list.Status, list.Body)
	}
	if strings.Contains(list.Body, "fingerprint") || strings.Contains(list.Body, "private_key") || strings.Contains(list.Body, "PRIVATE KEY") {
		t.Fatalf("the list exposes pinning details: %s", list.Body)
	}
	if got := root.Do("GET", "/api/v1/hosts/"+uuid.NewString(), nil); got.Status != 404 {
		t.Fatalf("%d", got.Status)
	}
	if got := root.Do("GET", "/api/v1/hosts/not-a-uuid", nil); got.Status != 400 {
		t.Fatalf("%d", got.Status)
	}
}

func TestHostDetailShowsAppsMetricsAndHistory(t *testing.T) {
	r := newRig(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := person(t, r.app, "root")
	h := r.enroll("web-1")
	a := r.connect(h, &pb.ManagedApp{App: "s-aaaaaaaaaaaa", Image: "nginx:1", State: "running"})
	a.Reply("", &pb.Metrics{Host: &pb.HostMetrics{CpuPct: 3, MemTotal: 1 << 30}})
	eventually(t, 5*time.Second, "metrics", func() bool {
		_, err := r.app.Store.LatestHostMetrics(context.Background(), h.Host.ID)
		return err == nil
	})
	got := root.Do("GET", "/api/v1/hosts/"+h.Host.ID.String(), nil)
	for _, w := range []string{`"status":"online"`, `"app":"s-aaaaaaaaaaaa"`, `"image":"nginx:1"`, `"cpu_pct":3`, `"kind":"connected"`, `"agent_version":"fake-1"`} {
		if !strings.Contains(got.Body, w) {
			t.Fatalf("%d lacks %s: %s", got.Status, w, got.Body)
		}
	}
}

func TestDisablingOverTheAPIHangsUpAtOnce(t *testing.T) {
	r := newRig(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := person(t, r.app, "root")
	h := r.enroll("web-1")
	a := r.connect(h)

	got := root.Do("POST", "/api/v1/hosts/"+h.Host.ID.String()+"/disable", nil)
	if got.Status != 200 || !strings.Contains(got.Body, `"status":"disabled"`) {
		t.Fatalf("%d %s", got.Status, got.Body)
	}
	// Kick, not the 5-second heartbeat check: it must be quick.
	if _, ok := a.Closed(2 * time.Second); !ok {
		t.Fatal("the agent was still connected two seconds after disabling its host")
	}
	if r.status(h) != "disabled" {
		t.Fatalf("status %s", r.status(h))
	}
	if au := root.Do("GET", "/api/v1/orgs/none/audit", nil); au.Status != 404 {
		t.Fatalf("%d", au.Status)
	}
	var n int
	_ = r.app.Store.Pool.QueryRow(context.Background(), `select count(*) from audit_log where action = 'host.disable' and org_id is null`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d audit entries for the disable", n)
	}
	if en := root.Do("POST", "/api/v1/hosts/"+h.Host.ID.String()+"/enable", nil); en.Status != 200 || !strings.Contains(en.Body, `"status":"pending"`) {
		t.Fatalf("%d %s", en.Status, en.Body)
	}
	b := r.connect(h) // it can come back
	_ = b
}
