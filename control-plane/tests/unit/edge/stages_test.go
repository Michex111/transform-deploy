package edge_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/requestlog"
)

// The stages run in the order the dashboard draws, the first to answer ends the request, and its kind is what the
// metrics and the request log see.
func TestStagesRunInTheDashboardsOrderAndTheFirstAnswerEndsTheRequest(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("service")) }))
	defer up.Close()
	var mu sync.Mutex
	var seen []string
	answerAt := ""
	stage := func(name string) edge.Stage {
		return edge.StageFunc(func(x *edge.Exchange) bool {
			mu.Lock()
			seen = append(seen, name)
			mu.Unlock()
			if name == answerAt {
				http.Error(x.W, "answered by "+name, http.StatusTeapot)
				return true
			}
			return false
		})
	}
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, func(h *edge.Handler) {
		h.Reserved, h.Firewall, h.Protection, h.Beacons = stage("reserved"), stage("firewall"), stage("protection"), stage("beacons")
		h.Redirects, h.Routing, h.Cache, h.Sleep = stage("redirects"), stage("routing"), stage("cache"), stage("sleep")
	})
	all := []string{"reserved", "firewall", "protection", "beacons", "redirects", "routing", "cache", "sleep"}
	mu.Lock()
	seen = nil
	mu.Unlock()
	if _, body := r.do("a.example.org", "GET", "/", nil); body != "service" {
		t.Fatalf("nobody answered, so the service should: %q", body)
	}
	if strings.Join(seen, ",") != strings.Join(all, ",") {
		t.Fatalf("order: %v", seen)
	}
	for i, name := range all {
		answerAt = name
		mu.Lock()
		seen = nil
		mu.Unlock()
		ans, body := r.do("a.example.org", "GET", "/", nil)
		if ans.StatusCode != http.StatusTeapot || !strings.Contains(body, name) || strings.Join(seen, ",") != strings.Join(all[:i+1], ",") {
			t.Fatalf("%s: %d %q after %v", name, ans.StatusCode, body, seen)
		}
	}
	// A request for no site never reaches a stage.
	mu.Lock()
	seen = nil
	mu.Unlock()
	if ans, _ := r.do("nobody.example.org", "GET", "/", nil); ans.StatusCode != 404 || len(seen) != 0 {
		t.Fatalf("%d %v", ans.StatusCode, seen)
	}
}

// A stage can set a header on whatever answers, the service's own response included; what stages decide reaches the
// request log.
func TestStagesShapeTheResponseAndTheRecord(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		_, _ = w.Write([]byte("ok"))
	}))
	defer up.Close()
	cp := &collector{}
	cpSrv := httptest.NewServer(cp)
	defer cpSrv.Close()
	tel := &edge.Telemetry{URL: cpSrv.URL, Token: "a-long-shared-secret"}
	rt := route("a.example.org", up.Listener.Addr().String())
	rt.Environment, rt.IsDefault = "production", true
	var sawEnv string
	r := newRig(t, []edge.Route{rt}, func(h *edge.Handler) {
		h.Telemetry, h.RequestLog = tel, true
		h.Firewall = edge.StageFunc(func(x *edge.Exchange) bool {
			x.FirewallAction, x.FirewallRule = requestlog.Logged, "Watch the API"
			sawEnv = x.Route.Environment
			return false
		})
		h.Routing = edge.StageFunc(func(x *edge.Exchange) bool {
			x.SetResponseHeader("X-Frame-Options", "DENY")
			x.RoutePattern = "/blog/:slug"
			return false
		})
		h.Cache = edge.StageFunc(func(x *edge.Exchange) bool { x.Cache = requestlog.CacheMiss; return false })
	})
	ans, _ := r.do("a.example.org", "GET", "/blog/hello", nil)
	if got := ans.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("the routing rule's header did not replace the service's: %q", got)
	}
	if sawEnv != "production" {
		t.Fatalf("environment: %q", sawEnv)
	}
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(cp.records) != 1 {
		t.Fatalf("%d records", len(cp.records))
	}
	got := cp.records[0]
	if got.FirewallAction != "logged" || got.FirewallRule != "Watch the API" || got.Route != "/blog/:slug" || got.Cache != "MISS" {
		t.Fatalf("%+v", got)
	}
}

// The platform's own hostnames are answered before the route table, and are nobody's traffic.
func TestSystemHostsAnswerBeforeTheRouteTable(t *testing.T) {
	cp := &collector{}
	cpSrv := httptest.NewServer(cp)
	defer cpSrv.Close()
	tel := &edge.Telemetry{URL: cpSrv.URL, Token: "a-long-shared-secret"}
	r := newRig(t, []edge.Route{route("otel.apps.example.test", "127.0.0.1:1")}, func(h *edge.Handler) {
		h.Telemetry, h.RequestLog = tel, true
		h.SystemHosts = func(host string) http.Handler {
			if host != "otel.apps.example.test" {
				return nil
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "otlp") })
		}
	})
	if _, body := r.do("otel.apps.example.test", "POST", "/v1/traces", nil); body != "otlp" {
		t.Fatalf("%q", body)
	}
	_ = tel.Flush(context.Background())
	if len(cp.records) != 0 {
		t.Fatalf("a system host's request was a tenant's record: %+v", cp.records)
	}
}

// What an area configured reaches every hostname of the service environment.
func TestEnvironmentConfigurationIsSharedByTheServicesHostnames(t *testing.T) {
	id := uuid.New()
	env := edge.NewEnvConfig(id, map[string]any{"firewall": "rules v3"})
	a, b := route("a.example.org", "127.0.0.1:1"), route("b.example.org", "127.0.0.1:1")
	a.ServiceEnvID, b.ServiceEnvID, a.Env, b.Env = id, id, env, env
	tbl := edge.NewTable(a, b)
	ra, _ := tbl.Lookup("a.example.org")
	rb, _ := tbl.Lookup("b.example.org")
	if ra.Env.Part("firewall") != "rules v3" || rb.Env.Part("firewall") != "rules v3" || ra.Env.Part("cdn") != nil {
		t.Fatal("configuration not shared")
	}
	var none *edge.EnvConfig
	if none.Part("firewall") != nil {
		t.Fatal("a route without configuration has some")
	}
}
