package edge_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
)

func named(name string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) }))
}

func several(host string, ups ...string) edge.Route {
	return edge.Route{Host: host, OrgID: uuid.New(), ServiceEnvID: uuid.New(), Org: "acme", Service: "api", Upstream: ups[0], Upstreams: ups}
}

func TestRequestsAreSharedBetweenTheInstancesOfAService(t *testing.T) {
	a, b, c := named("a"), named("b"), named("c")
	defer a.Close()
	defer b.Close()
	defer c.Close()
	r := newRig(t, []edge.Route{several("api.test", a.Listener.Addr().String(), b.Listener.Addr().String(), c.Listener.Addr().String())}, nil)
	seen := map[string]int{}
	for range 30 {
		_, body := r.do("api.test", "GET", "/", nil)
		seen[body]++
	}
	if seen["a"] != 10 || seen["b"] != 10 || seen["c"] != 10 {
		t.Fatalf("%v", seen)
	}
}

func TestARequestThatCannotReachOneInstanceGoesToAnotherWhenItCanBeSentAgain(t *testing.T) {
	live, dead := named("live"), named("dead")
	deadAddr := dead.Listener.Addr().String()
	dead.Close()
	defer live.Close()
	r := newRig(t, []edge.Route{several("api.test", deadAddr, live.Listener.Addr().String())}, nil)
	for i := range 12 {
		if a, body := r.do("api.test", "GET", "/", nil); a.StatusCode != 200 || body != "live" {
			t.Fatalf("request %d: %d %q", i, a.StatusCode, body)
		}
	}
	// A request with a body is not sent twice: whoever sent it hears that it did not arrive.
	r2 := newRig(t, []edge.Route{several("api.test", deadAddr, live.Listener.Addr().String())}, nil)
	failed := 0
	for range 4 {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", r2.front.URL+"/", strings.NewReader("payload"))
		req.Host = "api.test"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusBadGateway {
			failed++
		}
	}
	if failed == 0 {
		t.Fatal("a request with a body that hit a dead instance was quietly sent again")
	}
}

func TestEveryInstanceDownIsOneAnswerNotAHang(t *testing.T) {
	a, b := named("a"), named("b")
	addrs := []string{a.Listener.Addr().String(), b.Listener.Addr().String()}
	a.Close()
	b.Close()
	r := newRig(t, []edge.Route{several("api.test", addrs...)}, nil)
	if a, _ := r.do("api.test", "GET", "/", nil); a.StatusCode != http.StatusBadGateway {
		t.Fatalf("%d", a.StatusCode)
	}
}

func TestATableWithOneUpstreamBehavesAsBefore(t *testing.T) {
	up := named("only")
	defer up.Close()
	rt := edge.Route{Host: "api.test", OrgID: uuid.New(), ServiceEnvID: uuid.New(), Org: "acme", Service: "api", Upstream: up.Listener.Addr().String()}
	r := newRig(t, []edge.Route{rt}, nil)
	for range 3 {
		if _, body := r.do("api.test", "GET", "/", nil); body != "only" {
			t.Fatalf("%q", body)
		}
	}
	got, ok := edge.NewTable(rt).Lookup("api.test")
	if !ok || len(got.Upstreams) != 1 || got.Upstreams[0] != rt.Upstream {
		t.Fatalf("%+v", got)
	}
}
