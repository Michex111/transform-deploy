package deploy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store/db"
)

func TestABuildThatProducesWhatAlreadyRunsDeploysNothing(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	first := w.lastBuild("api")
	w.finishBuild(first.ID)
	h.succeed(h.next())
	w.settled()

	// A watched file changed, but the image that came out is byte for byte the one that runs.
	prev := w.src.Head()
	w.src.Write("services/api/NOTES.txt", "irrelevant to the image\n")
	w.src.Commit("notes")
	_, p := w.pushHead(prev)
	if got := w.outcomes(p); got["api"] != "build" {
		t.Fatalf("%v", got)
	}
	second := w.lastBuild("api")
	if second.ID == first.ID {
		t.Fatal("expected a second build")
	}
	w.finishBuildAs(second.ID, *w.build(first.ID).ImageDigest)
	w.waitCount("api", 2)
	d := w.waitStatus(w.lastDeployment("api").ID, "skipped")
	if d.Error == nil || !strings.Contains(*d.Error, "already running") {
		t.Fatalf("%v", d.Error)
	}
	h.nothing(300 * time.Millisecond)
	// What is current still names the build that was really deployed.
	if se := w.serviceEnv("api"); se.CurrentBuildID.UUID != first.ID {
		t.Fatal("a skipped deployment moved the pointer")
	}
}

func TestTheRoleMatrixOfTheDeployEndpoints(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	h.succeed(h.next())
	h.succeed(h.next())
	w.settled()
	se := w.serviceEnv("api")
	dep := w.lastDeployment("api")
	base := "/api/v1/orgs/acme"

	type call struct {
		name, method, path string
		body               any
	}
	reads := []call{
		{"service envs", "GET", base + "/projects/" + w.proj.ID.String() + "/service-envs", nil},
		{"one service env", "GET", base + "/service-envs/" + se.ID.String(), nil},
		{"deployments", "GET", base + "/service-envs/" + se.ID.String() + "/deployments", nil},
		{"a deployment", "GET", base + "/deployments/" + dep.ID.String(), nil},
		{"variables", "GET", base + "/service-envs/" + se.ID.String() + "/env", nil},
	}
	writes := []call{
		{"set variables", "PATCH", base + "/service-envs/" + se.ID.String() + "/env", map[string]any{"set": []map[string]any{{"key": "X", "value": "1"}}}},
		{"deploy a build", "POST", base + "/service-envs/" + se.ID.String() + "/deployments", map[string]any{}},
		{"cancel", "POST", base + "/deployments/" + dep.ID.String() + "/cancel", nil},
		{"deploy the project", "POST", base + "/projects/" + w.proj.ID.String() + "/deploy", map[string]any{"environment": "production"}},
	}
	for _, c := range reads {
		for _, who := range []*actor{w.owner, w.dev, w.viewer} {
			if r := who.Do(c.method, c.path, c.body); r.Status != 200 {
				t.Errorf("%s as %s: %d %s", c.name, who.Name, r.Status, r.Body)
			}
		}
	}
	for _, c := range append(reads, writes...) {
		if r := w.outsider.Do(c.method, c.path, c.body); r.Status != 404 {
			t.Errorf("%s as an outsider: %d %s", c.name, r.Status, r.Body)
		}
		if r := w.app.Anonymous(c.method, c.path, c.body); r.Status != 401 {
			t.Errorf("%s anonymously: %d", c.name, r.Status)
		}
	}
	for _, c := range writes {
		if r := w.viewer.Do(c.method, c.path, c.body); r.Status != 403 {
			t.Errorf("%s as a viewer: %d %s", c.name, r.Status, r.Body)
		}
	}
	// Another organization's identifiers are not found through ours, and ours not through theirs.
	if r := w.owner.Do("POST", "/api/v1/orgs", map[string]string{"slug": "bravo", "name": "Bravo"}); r.Status != 201 {
		t.Fatal(r.Body)
	}
	for _, c := range reads {
		path := strings.Replace(c.path, "/orgs/acme/", "/orgs/bravo/", 1)
		if r := w.owner.Do(c.method, path, c.body); r.Status != 404 {
			t.Errorf("%s through another organization: %d %s", c.name, r.Status, r.Body)
		}
	}
	for _, c := range writes {
		path := strings.Replace(c.path, "/orgs/acme/", "/orgs/bravo/", 1)
		if r := w.owner.Do(c.method, path, c.body); r.Status != 404 {
			t.Errorf("%s through another organization: %d %s", c.name, r.Status, r.Body)
		}
	}
	h.nothing(200 * time.Millisecond)
}

func TestHostSettingsArePlatformAdminsAlone(t *testing.T) {
	w := newWorld(t, withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	h := w.enroll("host-1")
	root := newActor(t, w.app, "root")
	path := "/api/v1/hosts/" + h.Host.ID.String() + "/settings"
	body := map[string]any{"labels": map[string]string{"pool": "prod"}, "cpus": 8, "mem_total": int64(16) << 30, "private_ip": "10.1.2.3"}
	for _, who := range []*actor{w.owner, w.dev} {
		if r := who.Do("PATCH", path, body); r.Status != 403 && r.Status != 404 {
			t.Fatalf("%s: %d %s", who.Name, r.Status, r.Body)
		}
	}
	r := root.Do("PATCH", path, body)
	if r.Status != 200 || !strings.Contains(r.Body, `"pool":"prod"`) || !strings.Contains(r.Body, `"cpus":8`) || !strings.Contains(r.Body, `10.1.2.3`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	got, _ := w.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.PrivateIp == nil || got.PrivateIp.String() != "10.1.2.3" || !got.Cpus.Valid || got.Cpus.Int32 != 8 {
		t.Fatalf("%+v", got)
	}
	for name, bad := range map[string]map[string]any{
		"bad ip":    {"private_ip": "not an ip"},
		"bad label": {"labels": map[string]string{"x y": "z"}},
		"unknown":   {"admin": true},
		"too many":  {"labels": tooManyLabels()},
		"negative":  {"cpus": -1},
		"huge cpus": {"cpus": 100000},
	} {
		if r := root.Do("PATCH", path, bad); r.Status != 400 && r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	// A patch changes only what it names.
	if r := root.Do("PATCH", path, map[string]any{"cpus": 4}); r.Status != 200 || !strings.Contains(r.Body, `"pool":"prod"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/acme/audit", nil); strings.Contains(r.Body, "host.update") {
		t.Fatal("a platform action showed up in an organization's audit log")
	}
}

func tooManyLabels() map[string]string {
	m := map[string]string{}
	for i := range 40 {
		m["k"+strings.Repeat("x", i)] = "v"
	}
	return m
}

func TestADeploymentThatCannotBeCarriedOutEndsWithAnApologyNotAnInternalError(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	d := w.lastDeployment("api")
	w.waitStatus(d.ID, "in_progress")

	w.app.App.Deploys.Abandon(context.Background(), d.ID, errors.New("pq: connection to 10.0.0.7 refused (internal detail)"))
	got := w.waitStatus(d.ID, "failed")
	if got.Error == nil || !strings.Contains(*got.Error, "internal error") || strings.Contains(*got.Error, "10.0.0.7") {
		t.Fatalf("%v", got.Error)
	}
	if n := w.count(`select count(*) from port_allocations`); n != 0 {
		t.Fatalf("an abandoned first deployment holds %d ports", n)
	}
	// Abandoning something that has ended is a no-op.
	w.app.App.Deploys.Abandon(context.Background(), d.ID, errors.New("again"))
	_ = cmd
}

func TestAnIdenticalCommandIsSentOnceNoMatterHowOftenItIsSubmitted(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	gw := w.app.App.Gateway
	id := "c-" + uuid.NewString()
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_ContainerStatus{ContainerStatus: &pb.ContainerStatus{App: "s-aaaaaaaaaaaa"}}}
	for range 3 {
		got, err := gw.SubmitAs(context.Background(), h.Host.ID, id, cmd, time.Time{})
		if err != nil || got != id {
			t.Fatalf("%q %v", got, err)
		}
	}
	m := h.next()
	if m.RequestId != id {
		t.Fatalf("%v", m)
	}
	h.nothing(300 * time.Millisecond)
	// The same id for another host is refused: ids belong to one command.
	other := w.enroll("host-2")
	if _, err := gw.SubmitAs(context.Background(), other.Host.ID, id, cmd, time.Time{}); err == nil {
		t.Fatal("a request id was reused for another host")
	}
	for _, bad := range []string{"", "x", "c-short", "c-" + strings.Repeat("g", 36), "../../etc"} {
		if _, err := gw.SubmitAs(context.Background(), h.Host.ID, bad, cmd, time.Time{}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// ---------------------------------------------------------------- the vault

func TestValuesOpenOnlyWhereTheyWereSealed(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	ring, err := secrets.ParseRing(support_key)
	must(t, err)
	v := secrets.New(w.app.Store, ring)
	orgA, orgB := w.org.ID, uuid.New()
	_, err = w.app.Store.Pool.Exec(ctx, `insert into orgs (id, slug, name) values ($1, 'second', 'Second')`, orgB)
	must(t, err)
	envA, envB := uuid.New(), uuid.New()

	sealed, err := v.Seal(ctx, orgA, envA, "DB", []byte("hunter2"))
	must(t, err)
	if strings.Contains(string(sealed), "hunter2") {
		t.Fatal("plaintext in the ciphertext")
	}
	again, _ := v.Seal(ctx, orgA, envA, "DB", []byte("hunter2"))
	if string(again) == string(sealed) {
		t.Fatal("two seals of the same value are identical (nonce reuse)")
	}
	if got, err := v.Open(ctx, orgA, envA, "DB", sealed); err != nil || string(got) != "hunter2" {
		t.Fatalf("%q %v", got, err)
	}
	for name, open := range map[string]func() ([]byte, error){
		"another variable":     func() ([]byte, error) { return v.Open(ctx, orgA, envA, "OTHER", sealed) },
		"another service env":  func() ([]byte, error) { return v.Open(ctx, orgA, envB, "DB", sealed) },
		"another organization": func() ([]byte, error) { return v.Open(ctx, orgB, envA, "DB", sealed) },
		"a flipped bit": func() ([]byte, error) {
			c := append([]byte(nil), sealed...)
			c[len(c)-1] ^= 1
			return v.Open(ctx, orgA, envA, "DB", c)
		},
		"a truncated value": func() ([]byte, error) { return v.Open(ctx, orgA, envA, "DB", sealed[:len(sealed)-3]) },
		"nothing":           func() ([]byte, error) { return v.Open(ctx, orgA, envA, "DB", nil) },
		"an unknown format": func() ([]byte, error) {
			c := append([]byte(nil), sealed...)
			c[0] = 9
			return v.Open(ctx, orgA, envA, "DB", c)
		},
	} {
		if got, err := open(); err == nil || !errors.Is(err, secrets.ErrCorrupt) {
			t.Errorf("%s opened: %q %v", name, got, err)
		}
	}
	// The data key itself is stored wrapped, never in the clear.
	var wrapped []byte
	w.q(`select wrapped from org_keys where org_id = $1`, orgA).scan(&wrapped)
	if len(wrapped) < 40 {
		t.Fatalf("%d bytes", len(wrapped))
	}
	// Organizations have different keys.
	other, err := v.Seal(ctx, orgB, envA, "DB", []byte("hunter2"))
	must(t, err)
	if _, err := v.Open(ctx, orgA, envA, "DB", other); err == nil {
		t.Fatal("organizations share a key")
	}
	// A data key copied into another organization's row (a mix-up, or an attacker with
	// write access to the table) is bound to its organization and does not open there.
	_, err = w.app.Store.Pool.Exec(ctx, `update org_keys set wrapped = (select wrapped from org_keys where org_id = $1) where org_id = $2`, orgA, orgB)
	must(t, err)
	if _, err := secrets.New(w.app.Store, ring).Seal(ctx, orgB, envA, "DB", []byte("x")); !errors.Is(err, secrets.ErrCorrupt) {
		t.Fatalf("a data key copied between organizations still works: %v", err)
	}
}

const support_key = "test1:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestKeysRotateWithoutTouchingValues(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	oldRing, _ := secrets.ParseRing(support_key)
	oldV := secrets.New(w.app.Store, oldRing)
	env := uuid.New()
	sealed, err := oldV.Seal(ctx, w.org.ID, env, "K", []byte("value"))
	must(t, err)

	newKey, err := secrets.GenerateKey("test2")
	must(t, err)
	ring, err := secrets.ParseRing(newKey + "," + support_key)
	must(t, err)
	v := secrets.New(w.app.Store, ring)
	if got, err := v.Open(ctx, w.org.ID, env, "K", sealed); err != nil || string(got) != "value" {
		t.Fatalf("a ring that still holds the old key must open old values: %v", err)
	}
	// Before rewrapping, dropping the old key loses the data; the error says which key is missing.
	onlyNew, _ := secrets.ParseRing(newKey)
	if _, err := secrets.New(w.app.Store, onlyNew).Open(ctx, w.org.ID, env, "K", sealed); err == nil || !strings.Contains(err.Error(), `"test1"`) {
		t.Fatalf("%v", err)
	}
	// The command does the same, from the environment an operator would have.
	cfg := map[string]string{"CP_SECRETS_KEYS": newKey + "," + support_key, "CP_DATABASE_URL": w.app.DSN}
	var out, errOut strings.Builder
	if code := cpadmin.Secrets(ctx, []string{"rewrap"}, func(k string) string { return cfg[k] }, &out, &errOut); code != 0 {
		t.Fatalf("%d %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `1 organization key(s) now wrapped by "test2"`) {
		t.Fatal(out.String())
	}
	if n, err := v.Rewrap(ctx); err != nil || n != 0 {
		t.Fatalf("a second rewrap must find nothing to do: %d %v", n, err)
	}
	var keyID string
	w.q(`select key_id from org_keys where org_id = $1`, w.org.ID).scan(&keyID)
	if keyID != "test2" {
		t.Fatalf("%s", keyID)
	}
	// Now the old key can go, and the very same ciphertext still opens.
	if got, err := secrets.New(w.app.Store, onlyNew).Open(ctx, w.org.ID, env, "K", sealed); err != nil || string(got) != "value" {
		t.Fatalf("%v", err)
	}
	// A wrong key does not open anything.
	wrong, _ := secrets.GenerateKey("test1")
	wrongRing, _ := secrets.ParseRing(wrong)
	if _, err := secrets.New(w.app.Store, wrongRing).Open(ctx, w.org.ID, uuid.New(), "K", sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
}

func TestTwoReplicasCreatingAnOrganizationKeyAgree(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	ring, _ := secrets.ParseRing(support_key)
	org := uuid.New()
	_, err := w.app.Store.Pool.Exec(ctx, `insert into orgs (id, slug, name) values ($1, 'race', 'Race')`, org)
	must(t, err)
	env := uuid.New()
	type res struct {
		sealed []byte
		err    error
	}
	out := make(chan res, 8)
	for range 8 {
		go func() {
			v := secrets.New(w.app.Store, ring) // each has its own cache, like separate replicas
			s, err := v.Seal(ctx, org, env, "K", []byte("same"))
			out <- res{s, err}
		}()
	}
	var all [][]byte
	for range 8 {
		r := <-out
		must(t, r.err)
		all = append(all, r.sealed)
	}
	fresh := secrets.New(w.app.Store, ring)
	for i, s := range all {
		if got, err := fresh.Open(ctx, org, env, "K", s); err != nil || string(got) != "same" {
			t.Fatalf("value %d does not open with the key that was stored: %v", i, err)
		}
	}
	if n := w.count(`select count(*) from org_keys where org_id = $1`, org); n != 1 {
		t.Fatalf("%d keys", n)
	}
}

func TestWithoutAKeyRingEnvironmentVariablesAreUnavailable(t *testing.T) {
	w := newWorld(t, withEnv("CP_SECRETS_KEYS", ""))
	_, _ = w.pushHead(zero)
	se := w.serviceEnv("api")
	path := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/env"
	if r := w.owner.Do("GET", path, nil); r.Status != 503 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("PATCH", path, map[string]any{"set": []map[string]any{{"key": "A", "value": "1"}}}); r.Status != 503 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from env_vars`); n != 0 {
		t.Fatal("something was stored in the clear")
	}
	_ = db.Deployment{}
}

// ---------------------------------------------------------------- Phase 7: what a host says about itself

func ptrTo[T any](v T) *T { return &v }

func TestAHostDescribesItselfAndAnAdminCanOverrideIt(t *testing.T) {
	w := newWorld(t, withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	rootAdmin := newActor(t, w.app, "root")
	info := &pb.HostInfo{Cpus: 16, MemTotal: 32 << 30, PrivateIp: "10.4.5.6", Labels: map[string]string{"pool": "gpu"}}
	h := w.addHost("reporter", reporting(info))
	got, err := w.app.Store.GetHost(context.Background(), h.Host.ID)
	must(t, err)
	if !got.Cpus.Valid || got.Cpus.Int32 != 16 || got.MemTotal == nil || *got.MemTotal != 32<<30 || got.PrivateIp == nil || got.PrivateIp.String() != "10.4.5.6" || !strings.Contains(string(got.Labels), "gpu") {
		t.Fatalf("%+v", got)
	}
	if len(got.Overridden) != 0 {
		t.Fatalf("a report is not an override: %v", got.Overridden)
	}

	// An administrator's value wins over the report, and keeps winning when the host reconnects.
	patch := "/api/v1/hosts/" + h.Host.ID.String() + "/settings"
	if r := rootAdmin.Do("PATCH", patch, map[string]any{"private_ip": "10.9.9.9", "cpus": 4}); r.Status != 200 || !strings.Contains(r.Body, `"overrides":["cpus","private_ip"]`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	h.disconnect()
	h.connect()
	got, _ = w.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.PrivateIp.String() != "10.9.9.9" || got.Cpus.Int32 != 4 {
		t.Fatalf("a report replaced an administrator's value: %v %v", got.PrivateIp, got.Cpus)
	}
	if *got.MemTotal != 32<<30 || !strings.Contains(string(got.Labels), "gpu") {
		t.Fatalf("what nobody overrode must follow the host: %+v", got)
	}
	// Even the metrics report, which also carries the memory size, leaves an override alone.
	must(t, w.app.Store.SetHostResources(context.Background(), db.SetHostResourcesParams{ID: h.Host.ID, MemTotal: ptrTo(int64(64 << 30))}))
	if got, _ = w.app.Store.GetHost(context.Background(), h.Host.ID); *got.MemTotal != 64<<30 {
		t.Fatal("metrics should still update memory that nobody overrode")
	}
	if r := rootAdmin.Do("PATCH", patch, map[string]any{"mem_total": int64(8 << 30)}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	must(t, w.app.Store.SetHostResources(context.Background(), db.SetHostResourcesParams{ID: h.Host.ID, MemTotal: ptrTo(int64(64 << 30))}))
	if got, _ = w.app.Store.GetHost(context.Background(), h.Host.ID); *got.MemTotal != 8<<30 {
		t.Fatal("metrics replaced an override")
	}

	// Clearing a value hands the field back to the host, which fills it at its next Hello.
	if r := rootAdmin.Do("PATCH", patch, map[string]any{"private_ip": "", "cpus": 0}); r.Status != 200 || strings.Contains(r.Body, `"private_ip":"10.9.9.9"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	h.disconnect()
	h.connect()
	got, _ = w.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.PrivateIp.String() != "10.4.5.6" || got.Cpus.Int32 != 16 {
		t.Fatalf("%v %v", got.PrivateIp, got.Cpus)
	}
}

func TestNonsenseInAHelloIsIgnoredAndTheHostStillWorks(t *testing.T) {
	w := newWorld(t)
	bad := &pb.HostInfo{Cpus: 1 << 30, MemTotal: 1 << 63, PrivateIp: "169.254.169.254", Labels: map[string]string{"bad label": "x"}}
	h := w.addHost("liar", reporting(bad))
	got, _ := w.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.Status != "online" || got.Cpus.Valid || got.MemTotal != nil || got.PrivateIp != nil || strings.ReplaceAll(string(got.Labels), " ", "") != "{}" {
		t.Fatalf("%+v", got)
	}
}

func TestContainersArePublishedOnThePrivateAddressLimitedAndIsolated(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("private", reporting(&pb.HostInfo{PrivateIp: "10.4.5.6"}), capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	dc := cmd.GetDeployContainer()
	if dc.Ports[0].HostIp != "10.4.5.6" {
		t.Fatalf("%+v", dc.Ports)
	}
	if dc.Network != w.org.ID.String() || dc.Resources == nil || dc.Resources.MemoryBytes == 0 || dc.Resources.NanoCpus == 0 || dc.Resources.PidsLimit != 1024 {
		t.Fatalf("%+v %q", dc.Resources, dc.Network)
	}
	h.succeed(cmd)
	w.settled()

	// A host that has told us no address publishes on this machine only.
	h2 := w.addHost("anonymous", capacity(8, 16384))
	w.finishBuild(w.lastBuild("worker").ID)
	var got *pb.DeployContainer
	for _, hh := range []*host{h, h2} {
		if m, err := hh.Agent.Next(5 * time.Second); err == nil && m.GetDeployContainer() != nil {
			got = m.GetDeployContainer()
			hh.succeed(m)
		}
	}
	if got == nil {
		t.Fatal("the worker was not deployed anywhere")
	}
	if got.Ports[0].HostIp != "10.4.5.6" && got.Ports[0].HostIp != "127.0.0.1" {
		t.Fatalf("%q: a service must never be published on every interface", got.Ports[0].HostIp)
	}
}

func TestAHostThatCannotReadItsMachineAnymoreKeepsWhatWeKnew(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("forgetful", reporting(&pb.HostInfo{Cpus: 8, MemTotal: 8 << 30, PrivateIp: "10.4.5.6", Labels: map[string]string{"pool": "a"}}))
	// The next time it connects it says nothing at all (an older agent, or a failed read).
	reports.Store(h.Host.ID, &pb.HostInfo{})
	h.disconnect()
	h.connect()
	got, _ := w.app.Store.GetHost(context.Background(), h.Host.ID)
	if !got.Cpus.Valid || got.MemTotal == nil || got.PrivateIp == nil || !strings.Contains(string(got.Labels), `"pool"`) {
		t.Fatalf("silence erased what the host had reported: %+v", got)
	}
	// Labels the host reports change when the host's labels change.
	reports.Store(h.Host.ID, &pb.HostInfo{Labels: map[string]string{"pool": "b"}})
	h.disconnect()
	h.connect()
	if got, _ = w.app.Store.GetHost(context.Background(), h.Host.ID); !strings.Contains(string(got.Labels), `"b"`) {
		t.Fatalf("%s", got.Labels)
	}
}
