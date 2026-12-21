package deploy_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

const platformDomain = "apps.example.test"

// txtDNS is the DNS the control plane checks domains against.
type txtDNS struct {
	mu      sync.Mutex
	records map[string][]string
	failing bool
}

func (d *txtDNS) set(name string, values ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.records == nil {
		d.records = map[string][]string{}
	}
	d.records[name] = values
}

func (d *txtDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failing {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if v, ok := d.records[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

type edgeRig struct {
	w         *world
	srv       *edge.Server
	url       string
	secureURL string
	admin     string
	logs      *bytes.Buffer
	cancel    context.CancelFunc
	done      chan struct{}
}

// startEdge runs the router against the world's database, serving on free local ports.
func (w *world) startEdge(mod ...func(*config.EdgeRole, *edge.Server)) *edgeRig {
	w.t.Helper()
	logs := &bytes.Buffer{}
	cfg := &config.EdgeRole{
		Env: "development", ShutdownGrace: time.Second, SitesPrefix: "sites", SitesBucket: "",
		Edge: config.Edge{Domain: platformDomain, TLS: "off", ReloadEvery: time.Hour, ResponseWait: 2 * time.Second, MaxHeaderSize: 64 << 10, CacheMB: 16},
	}
	srv, err := edge.New(cfg, slog.New(slog.NewJSONHandler(&syncWriter{w: logs}, nil)), w.app.Store)
	must(w.t, err)
	for _, m := range mod {
		m(cfg, srv)
	}
	var lns edge.Listeners
	lns.HTTP, err = (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	must(w.t, err)
	lns.Admin, err = (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	must(w.t, err)
	if cfg.Edge.TLS != "off" {
		lns.HTTPS, err = (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
		must(w.t, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &edgeRig{w: w, srv: srv, url: "http://" + lns.HTTP.Addr().String(), secureURL: func() string {
		if lns.HTTPS == nil {
			return ""
		}
		return "https://" + lns.HTTPS.Addr().String()
	}(), admin: "http://" + lns.Admin.Addr().String(), logs: logs, cancel: cancel, done: make(chan struct{})}
	go func() { defer close(e.done); _ = srv.Serve(ctx, lns) }()
	w.t.Cleanup(func() { cancel(); <-e.done })
	return e
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// answer is what the router said (the body is read and closed already).
type answer struct {
	StatusCode int
	Header     http.Header
}

func (e *edgeRig) get(host, path string, hdr ...string) (*answer, string) {
	e.w.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), "GET", e.url+path, nil)
	req.Host = host
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	must(e.w.t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return &answer{StatusCode: resp.StatusCode, Header: resp.Header}, string(b)
}

// waitReloaded waits until the router has read the routes again after t.
func (e *edgeRig) waitReloaded(t time.Time) {
	e.w.t.Helper()
	eventually(e.w.t, 10*time.Second, "the router to reload", func() bool { return e.srv.Loader.LastLoad().After(t) })
}

// waitServes waits until the router answers host with the given status.
func (e *edgeRig) waitServes(host string, status int) string {
	e.w.t.Helper()
	var body string
	eventually(e.w.t, 10*time.Second, fmt.Sprintf("%s to answer %d", host, status), func() bool {
		var resp *answer
		resp, body = e.get(host, "/")
		return resp.StatusCode == status
	})
	return body
}

// deployAPI deploys the api service and publishes an application where the agent was told to publish it.
func (w *world) deployAPI(h *host, handler http.Handler) (upstream *httptest.Server, hostname string) {
	w.t.Helper()
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	p := cmd.GetDeployContainer().Ports[0]
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf("%s:%d", p.HostIp, p.HostPort))
	must(w.t, err)
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = ln
	srv.Start()
	w.t.Cleanup(srv.Close)
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	return srv, w.platformHostname("api")
}

func (w *world) platformHostname(service string) string {
	w.t.Helper()
	var host string
	eventually(w.t, 10*time.Second, "a platform hostname for "+service, func() bool {
		se := w.serviceEnv(service)
		d, err := w.app.Store.GetPlatformDomain(context.Background(), se.ID)
		if err != nil {
			return false
		}
		host = d.Hostname
		return true
	})
	return host
}

func TestADeployedServiceIsReachedByItsPlatformName(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	var seen *http.Request
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		seen = r.Clone(context.Background())
		_, _ = fmt.Fprint(rw, "hello from the api")
	}))
	if name != "api-acme."+platformDomain {
		t.Fatalf("%q", name)
	}
	e := w.startEdge()
	if body := e.waitServes(name, 200); body != "hello from the api" {
		t.Fatalf("%q", body)
	}
	if seen.Host != name || seen.Header.Get("X-Forwarded-Proto") != "http" || seen.Header.Get("X-Request-Id") == "" {
		t.Fatalf("%v", seen.Header)
	}
	// Other names are not served, whatever they look like.
	for _, host := range []string{"worker-acme." + platformDomain, "api-acme.apps.example.org", platformDomain, "api-other." + platformDomain} {
		if resp, _ := e.get(host, "/"); resp.StatusCode != 404 {
			t.Errorf("%s -> %d", host, resp.StatusCode)
		}
	}
	// The admin address is for operators: health, readiness, metrics.
	for path, want := range map[string]string{"/healthz": "ok", "/readyz": "ready", "/metrics": "edge_requests_total"} {
		resp, err := adminGet(e.admin + path)
		must(t, err)
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), want) {
			t.Errorf("%s -> %d %s", path, resp.StatusCode, b)
		}
	}
}

func TestCustomDomainsServeOnlyAfterTheirOwnerProvesControl(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	dns := &txtDNS{}
	w.app.App.API.TXT = dns
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(rw, "api:"+r.Host) }))
	e := w.startEdge()
	se := w.serviceEnv("api")
	base := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/domains"

	// Only organization admins claim names; others cannot even tell the service exists.
	body := map[string]string{"hostname": "app.customer.example.org"}
	if r := w.dev.Do("POST", base, body); r.Status != 403 {
		t.Fatalf("developer: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("POST", base, body); r.Status != 403 {
		t.Fatalf("viewer: %d %s", r.Status, r.Body)
	}
	if r := w.outsider.Do("POST", base, body); r.Status != 404 {
		t.Fatalf("outsider: %d %s", r.Status, r.Body)
	}
	if r := w.app.Anonymous("POST", base, body); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
	claimedAt := time.Now()
	r := w.owner.Do("POST", base, body)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var d struct {
		ID       uuid.UUID
		Hostname string
		Kind     string
		Verified bool
		URL      *string
		DNS      *struct {
			TxtName     string `json:"txt_name"`
			TxtValue    string `json:"txt_value"`
			CnameTarget string `json:"cname_target"`
		}
	}
	r.JSON(&d)
	if d.Kind != "custom" || d.Verified || d.URL != nil || d.DNS == nil || d.DNS.TxtName != "_transform-challenge.app.customer.example.org" ||
		!strings.HasPrefix(d.DNS.TxtValue, "transform-verify=") || len(d.DNS.TxtValue) < 40 || d.DNS.CnameTarget != "edge."+platformDomain {
		t.Fatalf("%s", r.Body)
	}
	verify := "/api/v1/orgs/acme/domains/" + d.ID.String() + "/verify"

	// An unverified claim serves nothing (once the router has looked at it: it is told about every change).
	e.waitReloaded(claimedAt)
	if resp, _ := e.get("app.customer.example.org", "/"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	// Not in DNS yet; DNS broken; the wrong record; the right record on the wrong name.
	if r := w.owner.Do("POST", verify, nil); r.Status != 409 || !strings.Contains(r.Body, "verification_failed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dns.failing = true
	if r := w.owner.Do("POST", verify, nil); r.Status != 409 || !strings.Contains(r.Body, "dns_unavailable") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dns.failing = false
	dns.set(d.DNS.TxtName, "transform-verify=somebody-elses-token", "v=spf1 -all")
	if r := w.owner.Do("POST", verify, nil); r.Status != 409 || !strings.Contains(r.Body, "verification_failed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dns.set("_transform-challenge.other.customer.example.org", d.DNS.TxtValue)
	if r := w.owner.Do("POST", verify, nil); r.Status != 409 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if resp, _ := e.get("app.customer.example.org", "/"); resp.StatusCode != 404 {
		t.Fatal("served before it was verified")
	}
	// Only admins verify.
	dns.set(d.DNS.TxtName, "unrelated", d.DNS.TxtValue)
	if r := w.dev.Do("POST", verify, nil); r.Status != 403 {
		t.Fatalf("%d", r.Status)
	}
	if r := w.outsider.Do("POST", verify, nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}

	// With the record in place it is verified, and the router starts serving it without a restart or a wait.
	r = w.owner.Do("POST", verify, nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"verified":true`) || !strings.Contains(r.Body, `"url":"http://app.customer.example.org"`) || strings.Contains(r.Body, "txt_value") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if body := e.waitServes("app.customer.example.org", 200); body != "api:app.customer.example.org" {
		t.Fatalf("%q", body)
	}
	// Verifying again changes nothing.
	if r := w.owner.Do("POST", verify, nil); r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}

	// Both names are listed (to everybody in the organization).
	list := w.viewer.Do("GET", base, nil)
	if list.Status != 200 || !strings.Contains(list.Body, "api-acme."+platformDomain) || !strings.Contains(list.Body, "app.customer.example.org") {
		t.Fatalf("%d %s", list.Status, list.Body)
	}
	if r := w.outsider.Do("GET", base, nil); r.Status != 404 {
		t.Fatal(r.Status)
	}

	// Removing it stops it at once; the platform's own name stays, and cannot be removed.
	if r := w.dev.Do("DELETE", "/api/v1/orgs/acme/domains/"+d.ID.String(), nil); r.Status != 403 {
		t.Fatal(r.Status)
	}
	if r := w.owner.Do("DELETE", "/api/v1/orgs/acme/domains/"+d.ID.String(), nil); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	e.waitServes("app.customer.example.org", 404)
	e.waitServes("api-acme."+platformDomain, 200)
	pd, _ := w.app.Store.GetPlatformDomain(context.Background(), se.ID)
	if r := w.owner.Do("DELETE", "/api/v1/orgs/acme/domains/"+pd.ID.String(), nil); r.Status != 409 || !strings.Contains(r.Body, "platform_domain") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("DELETE", "/api/v1/orgs/acme/domains/"+d.ID.String(), nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
}

func TestOnlyTheFirstToProveControlOfANameGetsIt(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	dns := &txtDNS{}
	w.app.App.API.TXT = dns
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.finishBuild(w.lastBuild("worker").ID)
	h.succeed(h.next())
	w.settled()
	api, worker := w.serviceEnv("api"), w.serviceEnv("worker")

	claim := func(se db.ServiceEnv, host string) (id uuid.UUID, txt, val string) {
		r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/domains", map[string]string{"hostname": host})
		if r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		var d struct {
			ID  uuid.UUID
			DNS struct {
				TxtName  string `json:"txt_name"`
				TxtValue string `json:"txt_value"`
			}
		}
		r.JSON(&d)
		return d.ID, d.DNS.TxtName, d.DNS.TxtValue
	}
	// Anyone can claim a name, including a name that is not theirs; that must not lock the real owner out.
	squatter, txt, _ := claim(worker, "shop.customer.example.org")
	owner, _, ownerVal := claim(api, "shop.customer.example.org")
	if squatter == owner {
		t.Fatal("two claims share an id")
	}
	// A claim twice by the same service environment is refused.
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+api.ID.String()+"/domains", map[string]string{"hostname": "shop.customer.example.org"}); r.Status != 409 || !strings.Contains(r.Body, "already_claimed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Each claim has its own token, so the squatter's cannot verify the owner's claim, and the DNS record of one proves one.
	dns.set(txt, ownerVal)
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/domains/"+squatter.String()+"/verify", nil); r.Status != 409 {
		t.Fatalf("a claim was verified with someone else's token: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/domains/"+owner.String()+"/verify", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Once it is taken, the other claim can never be verified, whatever DNS says.
	var squatterVal string
	for _, d := range func() []db.Domain {
		ds, _ := w.app.Store.ListDomains(context.Background(), db.ListDomainsParams{OrgID: w.org.ID, ServiceEnvID: worker.ID})
		return ds
	}() {
		if d.Hostname == "shop.customer.example.org" {
			squatterVal = "transform-verify=" + *d.VerificationToken
		}
	}
	dns.set(txt, squatterVal)
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/domains/"+squatter.String()+"/verify", nil); r.Status != 409 || !strings.Contains(r.Body, "domain_taken") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from domains where hostname = 'shop.customer.example.org' and verified_at is not null`); n != 1 {
		t.Fatalf("%d verified claims", n)
	}
}

func TestHostnamesAUserMayNotClaimAreRefused(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	w.setPlan("team") // room for the ten domains below
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployAPI(h, http.NotFoundHandler())
	se := w.serviceEnv("api")
	base := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/domains"
	for _, bad := range []string{"", "localhost", "10.0.0.1", platformDomain, "evil-acme." + platformDomain, "a.b." + platformDomain, "db.internal", "x_y.example.org", "http://app.example.org", "app.example.org/path"} {
		if r := w.owner.Do("POST", base, map[string]string{"hostname": bad}); r.Status != 422 && r.Status != 400 {
			t.Errorf("%q -> %d %s", bad, r.Status, r.Body)
		}
	}
	for i := 0; i < 10; i++ {
		if r := w.owner.Do("POST", base, map[string]string{"hostname": fmt.Sprintf("h%d.customer.example.org", i)}); r.Status != 201 {
			t.Fatalf("%d: %d %s", i, r.Status, r.Body)
		}
	}
	if r := w.owner.Do("POST", base, map[string]string{"hostname": "h11.customer.example.org"}); r.Status != 409 || !strings.Contains(r.Body, "too_many_domains") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Spaces, a trailing dot and capitals are tidied, not refused.
	if r := w.owner.Do("DELETE", "/api/v1/orgs/acme/domains/"+firstCustom(t, w, se).String(), nil); r.Status != 204 {
		t.Fatal(r.Status)
	}
	if r := w.owner.Do("POST", base, map[string]string{"hostname": "  Tidy.Customer.Example.org. "}); r.Status != 201 || !strings.Contains(r.Body, `"hostname":"tidy.customer.example.org"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func firstCustom(t *testing.T, w *world, se db.ServiceEnv) uuid.UUID {
	ds, err := w.app.Store.ListDomains(context.Background(), db.ListDomainsParams{OrgID: w.org.ID, ServiceEnvID: se.ID})
	must(t, err)
	for _, d := range ds {
		if d.Kind == "custom" {
			return d.ID
		}
	}
	t.Fatal("no custom domain")
	return uuid.Nil
}

func TestPlatformNamesNeverCollideAndStayPut(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	api, worker := w.serviceEnv("api"), w.serviceEnv("worker")
	// Somebody already holds the name the worker would get.
	_, err := w.app.Store.InsertPlatformDomain(context.Background(), db.InsertPlatformDomainParams{OrgID: w.org.ID, ServiceEnvID: api.ID, Hostname: "worker-acme." + platformDomain})
	must(t, err)
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.finishBuild(w.lastBuild("worker").ID)
	h.succeed(h.next())
	w.settled()

	got := w.platformHostname("worker")
	short := strings.ReplaceAll(worker.ID.String(), "-", "")[:6]
	if got != "worker-acme-"+short+"."+platformDomain {
		t.Fatalf("%q", got)
	}
	if again := w.platformHostname("api"); again != "worker-acme."+platformDomain {
		t.Fatalf("a name that was given is kept: %q", again)
	}
	// Asking again changes nothing.
	must(t, w.app.App.Deploys.EnsurePlatformDomain(context.Background(), worker.ID))
	if w.platformHostname("worker") != got {
		t.Fatal("the name moved")
	}
	if n := w.count(`select count(*) from domains where kind = 'platform'`); n != 2 {
		t.Fatalf("%d", n)
	}
	// The sweep names what was deployed before names were turned on.
	_, err = w.app.Store.Pool.Exec(context.Background(), `delete from domains where service_env_id = $1`, worker.ID)
	must(t, err)
	must(t, w.app.App.Deploys.Sweep(context.Background()))
	if w.platformHostname("worker") != "worker-acme."+platformDomain && w.platformHostname("worker") != got {
		t.Fatalf("%q", w.platformHostname("worker"))
	}
}

func TestNothingIsServedWhileNothingIsDeployed(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next() // sent, not yet answered
	e := w.startEdge()
	se := w.serviceEnv("api")
	if _, err := w.app.Store.GetPlatformDomain(context.Background(), se.ID); err == nil {
		t.Fatal("a name was given before anything ran")
	}
	if resp, _ := e.get("api-acme."+platformDomain, "/"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	// A deployment that fails leaves no route either.
	h.fail(cmd, pb.ErrorCode_INTERNAL, "boom", "")
	w.waitStatus(w.lastDeployment("api").ID, "failed")
	time.Sleep(300 * time.Millisecond)
	if resp, _ := e.get("api-acme."+platformDomain, "/"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	if n := w.count(`select count(*) from domains`); n != 0 {
		t.Fatalf("%d names for a service that never ran", n)
	}
}

func TestTheRouterFollowsARedeploymentAndASilentChangeIsStillFoundByTheTimer(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(rw, "v1") }))
	// A router that is never told about changes (as if notifications were lost) reloads on its timer.
	e := w.startEdge(func(c *config.EdgeRole, _ *edge.Server) { c.Edge.ReloadEvery = 300 * time.Millisecond })
	e.waitServes(name, 200)

	se := w.serviceEnv("api")
	// Move the service to another port: the pointer moves to a new deployment, which the router follows.
	if r := w.setEnv("api", w.owner, [3]string{"GREETING", "hi", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	cmd := h.next()
	p := cmd.GetDeployContainer().Ports[0]
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf("%s:%d", p.HostIp, p.HostPort))
	if err != nil {
		t.Skip("the port is still held by the first upstream")
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(rw, "v2") }))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	_ = se
	eventually(t, 10*time.Second, "the router to follow", func() bool { _, b := e.get(name, "/"); return b == "v2" })
}

func TestARouterWithoutNotificationsStillConvergesAndReportsReadiness(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	e := w.startEdge()
	eventually(t, 5*time.Second, "readiness", func() bool {
		resp, err := adminGet(e.admin + "/readyz")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == 200
	})
	if e.srv.Loader.LastLoad().IsZero() {
		t.Fatal("no load")
	}
}

type fakeSites struct {
	mu    sync.Mutex
	files map[string]string
	asked []string
}

type fakeObject struct {
	*strings.Reader
	size int64
}

func (fakeObject) Close() error { return nil }
func (o fakeObject) Info() edge.SiteInfo {
	return edge.SiteInfo{ContentType: "text/html; charset=utf-8", Size: o.size, ModTime: time.Unix(1700000000, 0)}
}

func (f *fakeSites) Open(_ context.Context, key string) (edge.SiteObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, key)
	body, ok := f.files[key]
	if !ok {
		return nil, edge.ErrNoObject
	}
	return fakeObject{Reader: strings.NewReader(body), size: int64(len(body))}, nil
}

func TestAStaticSiteIsServedFromWhereTheHostPublishedIt(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain), withEnv("CP_SITES_BUCKET", "site-bucket"), withEnv("CP_SITES_ENDPOINT", "http://s3.test:9000"))
	w.app.App.Deploys.Blob = presigner{}
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.finishBuild(w.lastBuild("web").ID)
	cmd := h.next()
	prefix := cmd.GetDeployStaticSite().Target.Prefix // where the agent will put index.html
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("web").ID, "succeeded")
	name := w.platformHostname("web")
	if name != "web-acme."+platformDomain {
		t.Fatalf("%q", name)
	}

	// The router reads from the very prefix the agent was told to write to.
	sites := &fakeSites{files: map[string]string{prefix + "/index.html": "<h1>the shop</h1>", prefix + "/docs/index.html": "<h1>docs</h1>"}}
	e := w.startEdge(func(c *config.EdgeRole, s *edge.Server) { s.Sites = sites })
	if body := e.waitServes(name, 200); body != "<h1>the shop</h1>" {
		t.Fatalf("%q (asked for %v)", body, sites.asked)
	}
	if _, body := e.get(name, "/docs/"); body != "<h1>docs</h1>" {
		t.Fatalf("%q", body)
	}
	if resp, _ := e.get(name, "/missing"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	// Static sites hold no port and no upstream.
	if n := w.count(`select count(*) from deployment_targets where host_ip is not null`); n != 0 {
		t.Fatalf("%d static targets have an address", n)
	}
}

func TestEveryContainerTargetRemembersWhereItWasPublished(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("private", reporting(&pb.HostInfo{PrivateIp: "10.4.5.6"}), capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	var ip string
	w.q(`select host(host_ip) from deployment_targets where port is not null`).scan(&ip)
	if ip != "10.4.5.6" || cmd.GetDeployContainer().Ports[0].HostIp != "10.4.5.6" {
		t.Fatalf("%q", ip)
	}
	// The address changing later does not move the service in the router's table: it is where it was published.
	_, err := w.app.Store.Pool.Exec(context.Background(), `update hosts set private_ip = '10.9.9.9'`)
	must(t, err)
	e := w.startEdge()
	_ = e
	eventually(t, 5*time.Second, "routes", func() bool { return e.srv.Loader.Table().Len() > 0 })
	r, _ := e.srv.Loader.Table().Lookup("api-acme." + platformDomain)
	if r == nil || r.Upstream != fmt.Sprintf("10.4.5.6:%d", cmd.GetDeployContainer().Ports[0].HostPort) {
		t.Fatalf("%+v", r)
	}
}

func TestWithTLSOnPlainRequestsAreSentToHTTPSAndOnlyForNamesThatAreServed(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(rw, "secure api; proto="+r.Header.Get("X-Forwarded-Proto"))
	}))
	dir := t.TempDir()
	cert, key := selfSignedFor(t, dir, "*."+platformDomain)
	e := w.startEdge(func(c *config.EdgeRole, _ *edge.Server) {
		c.Edge.TLS, c.Edge.CertFile, c.Edge.KeyFile = "files", cert, key
	})
	e.waitServesRedirect(name)

	resp, _ := e.get(name, "/path?q=1")
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("%d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "https://"+name+":") || !strings.HasSuffix(loc, "/path?q=1") {
		t.Fatalf("%q", loc)
	}
	// A name nobody serves is not redirected anywhere: that would make the router an open redirector for any host.
	if resp, _ := e.get("evil.example.net", "/"); resp.StatusCode != 404 {
		t.Fatalf("%d", resp.StatusCode)
	}

	// Over TLS the service answers, and knows the client used https.
	pool := x509.NewCertPool()
	b, _ := os.ReadFile(cert)
	pool.AppendCertsFromPEM(b)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name}}}
	req, _ := http.NewRequestWithContext(context.Background(), "GET", e.secureURL+"/", nil)
	req.Host = name
	r2, err := client.Do(req)
	must(t, err)
	body, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.StatusCode != 200 || string(body) != "secure api; proto=https" {
		t.Fatalf("%d %q", r2.StatusCode, body)
	}
}

func (e *edgeRig) waitServesRedirect(host string) {
	e.w.t.Helper()
	eventually(e.w.t, 10*time.Second, host+" to be known", func() bool {
		resp, _ := e.get(host, "/")
		return resp.StatusCode == http.StatusPermanentRedirect
	})
}

func selfSignedFor(t *testing.T, dir, name string) (certFile, keyFile string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	kder, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	must(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600))
	return
}

func adminGet(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), "GET", url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req) //nolint:gosec // a local test address
}

// testSource is a platform area's configuration for the loader: one part per service environment, or a failure.
type testSource struct {
	mu    sync.Mutex
	parts map[uuid.UUID]any
	fail  bool
}

func (s *testSource) Name() string { return "test" }
func (s *testSource) Load(context.Context, *store.Store) (map[uuid.UUID]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return nil, errors.New("cannot read")
	}
	return s.parts, nil
}

// An area's configuration is loaded with the routes and reaches the service's hostnames with who they are; when one
// area cannot be read, the router keeps the whole table it had rather than serving without it.
func TestAreaConfigurationIsLoadedWithTheRoutesAndAFailureKeepsTheOldTable(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.NotFoundHandler())
	se := w.serviceEnv("api")
	src := &testSource{parts: map[uuid.UUID]any{se.ID: "v1", uuid.New(): "nobody's"}}
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) { srv.Loader.Sources = []edge.ConfigSource{src} })
	var rt *edge.Route
	eventually(t, 10*time.Second, "the route to load", func() bool {
		r, ok := e.srv.Loader.Table().Lookup(name)
		rt = r
		return ok
	})
	if rt.Env.Part("test") != "v1" || rt.Environment != "production" || !rt.IsDefault || rt.ProjectID != se.ProjectID {
		t.Fatalf("%+v", rt)
	}
	before := e.srv.Loader.Table()
	src.mu.Lock()
	src.fail = true
	src.mu.Unlock()
	if err := e.srv.Loader.Reload(context.Background()); err == nil {
		t.Fatal("a failing area did not fail the reload")
	}
	if e.srv.Loader.Table() != before {
		t.Fatal("the table changed although an area could not be read")
	}
}

// A team paused for reaching its spend limit has its sites answer 503 with why, until the pause is lifted.
func TestAPausedTeamsSitesSayWhy(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "up") }))
	e := w.startEdge()
	e.waitServes(name, 200)
	if _, err := w.app.Store.Pool.Exec(context.Background(), `insert into billing_accounts (org_id, paused_at) values ($1, now())`, w.org.ID); err != nil {
		t.Fatal(err)
	}
	body := e.waitServes(name, 503)
	if !strings.Contains(body, "reached its spend limit") {
		t.Fatalf("%q", body)
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update billing_accounts set paused_at = null where org_id = $1`, w.org.ID); err != nil {
		t.Fatal(err)
	}
	e.waitServes(name, 200)
}

// A non-production deployment protected by its team's password asks for it at the router, which reads the policy from
// the database like every other route change; the right password lets the visitor through to the service.
func TestTheRouterAsksForAProtectedDeploymentsPassword(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "up") }))
	e := w.startEdge()
	e.waitServes(name, 200)
	ctx := context.Background()
	hash, err := protection.HashPassword("let me in please")
	must(t, err)
	// Production is never protected: moving the project's default branch makes this deployment a preview.
	_, err = w.app.Store.Pool.Exec(ctx, `insert into org_protection (org_id, mode, password_hash, link_key) values ($1, 'password', $2, $3)`,
		w.org.ID, hash, protection.NewLinkKey())
	must(t, err)
	e.waitReloaded(time.Now())
	if resp, _ := e.get(name, "/"); resp.StatusCode != 200 {
		t.Fatalf("production was protected: %d", resp.StatusCode)
	}
	_, err = w.app.Store.Pool.Exec(ctx, `update projects set default_branch = 'not-this-one' where org_id = $1`, w.org.ID)
	must(t, err)
	_, err = w.app.Store.Pool.Exec(ctx, `update org_protection set updated_at = now() where org_id = $1`, w.org.ID) // pokes the routers
	must(t, err)
	if body := e.waitServes(name, 401); !strings.Contains(body, "Password required") {
		t.Fatalf("%q", body)
	}
	form := strings.NewReader(url.Values{"password": {"let me in please"}, "back": {"/"}}.Encode())
	req, _ := http.NewRequestWithContext(ctx, "POST", e.url+protection.PathPrefix, form)
	req.Host = name
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) != 1 {
		t.Fatalf("password: %d %v", resp.StatusCode, resp.Header)
	}
	c := resp.Cookies()[0]
	if got, body := e.get(name, "/", "Cookie", c.Name+"="+c.Value); got.StatusCode != 200 || body != "up" {
		t.Fatalf("with the cookie: %d %q", got.StatusCode, body)
	}
}

// A published firewall reaches the router like a route change: a rule that denies a user agent is enforced at once.
func TestTheRouterEnforcesAPublishedFirewall(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "up") }))
	e := w.startEdge()
	e.waitServes(name, 200)
	ctx := context.Background()
	var se uuid.UUID
	must(t, w.app.Store.Pool.QueryRow(ctx, `select service_env_id from domains where hostname = $1`, name).Scan(&se))
	live := `{"rules":[{"id":"r1","name":"No scrapers","description":"","enabled":true,
		"conditions":[[{"id":"c","attr":"ua","op":"contains","value":"scraper"}]],"action":{"action":"deny","params":{}}}],
		"ip_blocks":[],"bypasses":[],"bots":{"protection":"off","ai":"allow"},"known_bad_bots":"off"}`
	_, err := w.app.Store.Pool.Exec(ctx, `insert into firewall_configs (service_env_id, org_id, live, draft) values ($1, $2, $3, $3)`, se, w.org.ID, live)
	must(t, err)
	eventually(t, 10*time.Second, "the firewall to apply", func() bool {
		resp, _ := e.get(name, "/", "User-Agent", "a scraper")
		return resp.StatusCode == http.StatusForbidden
	})
	if resp, body := e.get(name, "/", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 200 || body != "up" {
		t.Fatalf("a browser was refused: %d %q", resp.StatusCode, body)
	}
}

// Redirects reach the router without a deploy, the router keeps what the service lets shared caches keep, and a purge
// made in the control plane empties it on the next reload.
func TestTheRouterRedirectsCachesAndPurges(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	var served atomic.Int64
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		served.Add(1)
		rw.Header().Set("Cache-Control", "s-maxage=600")
		rw.Header().Set("Cache-Tag", "home")
		_, _ = io.WriteString(rw, "up")
	}))
	e := w.startEdge()
	e.waitServes(name, 200)
	ctx := context.Background()
	var se uuid.UUID
	must(t, w.app.Store.Pool.QueryRow(ctx, `select service_env_id from domains where hostname = $1`, name).Scan(&se))
	_, err := w.app.Store.Pool.Exec(ctx, `insert into cdn_redirects (service_env_id, org_id, source, source_key, destination, status) values ($1, $2, '/old', '/old', '/new', 301)`, se, w.org.ID)
	must(t, err)
	eventually(t, 10*time.Second, "the redirect to apply", func() bool {
		resp, _ := e.get(name, "/old")
		return resp.StatusCode == http.StatusMovedPermanently && resp.Header.Get("Location") == "/new"
	})
	resp, _ := e.get(name, "/page")
	before := served.Load()
	again, body := e.get(name, "/page")
	if resp.Header.Get("X-Transform-Cache") != "MISS" || again.Header.Get("X-Transform-Cache") != "HIT" || body != "up" || served.Load() != before {
		t.Fatalf("%v %v %q", resp.Header, again.Header, body)
	}
	_, err = w.app.Store.Pool.Exec(ctx, `insert into cdn_purges (service_env_id, org_id, actor, kind, targets, layer) values ($1, $2, 'test', 'tag', '{home}', 'edge')`, se, w.org.ID)
	must(t, err)
	eventually(t, 10*time.Second, "the purge to apply", func() bool {
		resp, _ := e.get(name, "/page")
		return resp.Header.Get("X-Transform-Cache") == "MISS"
	})
}
