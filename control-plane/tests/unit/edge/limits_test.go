package edge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
)

func limitedRoute(host, upstream string, orgRate int, org uuid.UUID) edge.Route {
	return edge.Route{Host: host, OrgID: org, ServiceEnvID: uuid.New(), Org: "acme", Service: "api", Upstream: upstream, OrgRate: orgRate}
}

func upstream(t *testing.T) string {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	t.Cleanup(up.Close)
	return up.Listener.Addr().String()
}

// reply is what a limited request came back with.
type reply struct {
	status     int
	retryAfter string
}

// hit makes n requests to the router's host and returns how many were 200 and how many 429.
func hit(t *testing.T, r *rig, host string, n int, headers ...string) (ok, limited int, last reply) {
	t.Helper()
	for range n {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", r.front.URL+"/", nil)
		req.Host = host
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case 200:
			ok++
		case 429:
			limited++
		default:
			t.Fatalf("status %d", resp.StatusCode)
		}
		last = reply{status: resp.StatusCode, retryAfter: resp.Header.Get("Retry-After")}
	}
	return ok, limited, last
}

func TestAnOrganizationOverItsPlansRateGetsA429WithRetryAfterAndOthersDoNot(t *testing.T) {
	up := upstream(t)
	org := uuid.New()
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 5, org), limitedRoute("b.example.org", up, 0, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{} })
	// 5 a second, burst 10: the first ten pass at once, the rest in the same instant do not.
	ok, limited, last := hit(t, r, "a.example.org", 30)
	if ok < 10 || ok > 12 || limited != 30-ok {
		t.Fatalf("ok=%d limited=%d, want about the burst of 10", ok, limited)
	}
	if last.status != 429 || last.retryAfter == "" {
		t.Fatalf("a refusal says when to come back: %d %q", last.status, last.retryAfter)
	}
	// An organization with no limit (0) is never refused, and is unaffected by the other.
	if ok, limited, _ := hit(t, r, "b.example.org", 60); ok != 60 || limited != 0 {
		t.Fatalf("an unlimited plan: ok=%d limited=%d", ok, limited)
	}
}

func TestOrganizationsHaveBucketsOfTheirOwn(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 5, uuid.New()), limitedRoute("b.example.org", up, 5, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{} })
	hit(t, r, "a.example.org", 60) // a is out of requests
	if ok, _, _ := hit(t, r, "b.example.org", 8); ok != 8 {
		t.Fatalf("another organization on the same plan shared the bucket: %d of 8 passed", ok)
	}
}

func TestEachRouterTakesItsShareOfThePlansRate(t *testing.T) {
	up := upstream(t)
	org := uuid.New()
	live := 1
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 20, org)},
		func(h *edge.Handler) { h.Limits = &edge.Limits{Live: func() int { return live }} })
	// Alone, the router serves the whole rate: burst 40.
	if ok, _, _ := hit(t, r, "a.example.org", 80); ok < 40 || ok > 44 {
		t.Fatalf("alone: %d passed, want about 40", ok)
	}
	// With four routers alive each takes a quarter: 5 a second, burst 10 (a fresh bucket for the new rate).
	live = 4
	if ok, _, _ := hit(t, r, "a.example.org", 80); ok < 10 || ok > 14 {
		t.Fatalf("one of four routers: %d passed, want about 10", ok)
	}
}

func TestTheShareIsRoundedUpSoEveryRouterServesSomething(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 1, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{Live: func() int { return 5 }} })
	// 1 a second over 5 routers rounds up to 1 each (burst 2): it serves something, and it still limits.
	if ok, limited, _ := hit(t, r, "a.example.org", 10); ok < 2 || ok > 4 || limited == 0 {
		t.Fatalf("a plan of 1 a second over 5 routers: %d served, %d refused", ok, limited)
	}
}

func TestOneClientCannotUseUpWhatAHostnameAllows(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 0, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{ClientPerSec: 5, TrustForwarded: true} })
	// Behind a trusted balancer the client is the last forwarded address.
	ok, limited, _ := hit(t, r, "a.example.org", 30, "X-Forwarded-For", "198.51.100.1")
	if ok < 10 || ok > 12 || limited == 0 {
		t.Fatalf("client 1: ok=%d limited=%d", ok, limited)
	}
	// Another client of the same hostname is not affected.
	if ok, _, _ := hit(t, r, "a.example.org", 5, "X-Forwarded-For", "198.51.100.2"); ok != 5 {
		t.Fatalf("client 2: %d of 5 passed", ok)
	}
	// What a client puts first in the chain is not who it is: only the balancer's entry (last) counts. This
	// client has used up its bucket, so a made-up first entry must not give it a fresh one.
	hit(t, r, "a.example.org", 40, "X-Forwarded-For", "198.51.100.3")
	if ok, _, _ := hit(t, r, "a.example.org", 5, "X-Forwarded-For", "203.0.113."+strconv.Itoa(9)+", 198.51.100.3"); ok != 0 {
		t.Fatalf("a forged first entry chose a fresh bucket: %d of 5 passed", ok)
	}
}

func TestWithoutATrustedBalancerTheConnectionIsTheClient(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 0, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{ClientPerSec: 5} })
	ok, limited, _ := hit(t, r, "a.example.org", 30, "X-Forwarded-For", "1.1.1.1")
	more, _, _ := hit(t, r, "a.example.org", 10, "X-Forwarded-For", "2.2.2.2") // a different claim, the same connection
	if ok < 10 || limited == 0 || more > 2 {
		t.Fatalf("a client must not pick its own bucket: ok=%d limited=%d then %d", ok, limited, more)
	}
}

func TestTheClientLimitIsPerHostname(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 0, uuid.New()), limitedRoute("b.example.org", up, 0, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{ClientPerSec: 5} })
	hit(t, r, "a.example.org", 30)
	if ok, _, _ := hit(t, r, "b.example.org", 8); ok != 8 {
		t.Fatalf("one hostname's flood must not spend another's allowance: %d of 8", ok)
	}
}

func TestNoLimitsMeansNoRefusals(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 1, uuid.New())}, nil) // OrgRate set, but no Limits
	if ok, limited, _ := hit(t, r, "a.example.org", 50); ok != 50 || limited != 0 {
		t.Fatalf("ok=%d limited=%d", ok, limited)
	}
}

func TestConcurrentRequestsShareTheOrganizationsBucket(t *testing.T) {
	up := upstream(t)
	r := newRig(t, []edge.Route{limitedRoute("a.example.org", up, 10, uuid.New())},
		func(h *edge.Handler) { h.Limits = &edge.Limits{} })
	var mu sync.Mutex
	var okN, limN int
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, lim, _ := hit(t, r, "a.example.org", 10)
			mu.Lock()
			okN, limN = okN+ok, limN+lim
			mu.Unlock()
		}()
	}
	wg.Wait()
	if okN < 20 || okN > 24 || limN != 80-okN {
		t.Fatalf("80 requests against 10 a second (burst 20): ok=%d limited=%d", okN, limN)
	}
}
