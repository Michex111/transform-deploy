package edge_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/requestlog"
)

func TestTheClientIsTheConnectionUnlessABalancerWeTrustSaysOtherwise(t *testing.T) {
	r := httptest.NewRequestWithContext(context.Background(), "GET", "http://x/", nil)
	r.RemoteAddr = "203.0.113.7:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.9")
	if got := edge.ClientIP(r, false); got.String() != "203.0.113.7" {
		t.Fatalf("untrusted: %s", got)
	}
	// Behind a trusted balancer the last entry is what it saw; the first is what the client claims.
	if got := edge.ClientIP(r, true); got.String() != "198.51.100.9" {
		t.Fatalf("trusted: %s", got)
	}
	r.Header.Set("X-Forwarded-For", "not an address")
	if got := edge.ClientIP(r, true); got.String() != "203.0.113.7" {
		t.Fatalf("garbage falls back to the connection: %s", got)
	}
}

func TestLocationHeadersAreReadOnlyWhenWellFormed(t *testing.T) {
	g := edge.HeaderGeo{Country: "X-Country", ASN: "X-ASN", ASName: "X-AS-Name"}
	r := httptest.NewRequestWithContext(context.Background(), "GET", "http://x/", nil)
	r.Header.Set("X-Country", "de")
	r.Header.Set("X-ASN", "AS3320")
	r.Header.Set("X-AS-Name", "Deutsche Telekom AG")
	if got := g.Lookup(r, netip.Addr{}); got != (edge.GeoInfo{Country: "DE", ASN: 3320, ASName: "Deutsche Telekom AG"}) {
		t.Fatalf("%+v", got)
	}
	r.Header.Set("X-Country", "Germany")
	r.Header.Set("X-ASN", "-5")
	if got := g.Lookup(r, netip.Addr{}); got.Country != "" || got.ASN != 0 {
		t.Fatalf("malformed values were kept: %+v", got)
	}
}

// A crawler is named from its user agent, but verified only from an address its operator publishes.
func TestBotsAreNamedByUserAgentAndVerifiedByAddress(t *testing.T) {
	b := edge.KnownBots{}
	google := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	if got := b.Classify(google, netip.MustParseAddr("66.249.66.1")); got != (edge.Bot{Name: "Googlebot", Category: "search_engine", Verified: true}) {
		t.Fatalf("real Googlebot: %+v", got)
	}
	if got := b.Classify(google, netip.MustParseAddr("203.0.113.7")); got.Name != "Googlebot" || got.Verified {
		t.Fatalf("a fake Googlebot was verified: %+v", got)
	}
	for ua, cat := range map[string]string{"Mozilla/5.0 (compatible; GPTBot/1.1)": "ai_crawler", "Mozilla/5.0 HeadlessChrome/126.0": "automation",
		"python-requests/2.31": "automation", "facebookexternalhit/1.1": "preview"} {
		if got := b.Classify(ua, netip.Addr{}); got.Category != cat {
			t.Errorf("%s: %+v", ua, got)
		}
	}
	if got := b.Classify("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) Safari/605.1", netip.Addr{}); got.Name != "" {
		t.Fatalf("a browser is a bot: %+v", got)
	}
}

func TestRoutePatternsHideIdentifiers(t *testing.T) {
	for in, want := range map[string]string{
		"/v1/orders/8812": "/v1/orders/:id",
		"/v1/users/3f2a9c1e-1b2c-4d3e-8f90-1234567890ab": "/v1/users/:id",
		"/files/0123456789abcdef0123":                    "/files/:id",
		"/blog/launch":                                   "/blog/launch",
		"/":                                              "/",
		"":                                               "/",
		"/v2/items/ab12CD34ef56GH78ij90kl/edit":          "/v2/items/:id/edit",
	} {
		if got := edge.RoutePattern(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// collector stands in for the control plane: it keeps the metrics reports' count and the request records.
type collector struct {
	mu      sync.Mutex
	records []requestlog.Record
	paths   []string
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = append(c.paths, r.URL.Path)
	if r.URL.Path == "/internal/edge/requests" {
		if r.Header.Get("Content-Encoding") != "gzip" {
			http.Error(w, "want gzip", 400)
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var b requestlog.Batch
		if err := json.NewDecoder(zr).Decode(&b); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		c.records = append(c.records, b.Records...)
	}
	_, _ = w.Write([]byte(`{}`))
}

// Every request served for a tenant becomes one record, with who sent it and what was asked; of the query only the
// utm_* parameters are kept.
func TestEveryServedRequestIsReportedToTheRequestLog(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.WriteHeader(201)
		_, _ = w.Write([]byte("created"))
	}))
	defer up.Close()
	cp := &collector{}
	cpSrv := httptest.NewServer(cp)
	defer cpSrv.Close()
	tel := &edge.Telemetry{URL: cpSrv.URL, Token: "a-long-shared-secret"}
	rt := route("shop.example.org", up.Listener.Addr().String())
	r := newRig(t, []edge.Route{rt}, func(h *edge.Handler) {
		h.Telemetry, h.RequestLog, h.TrustForwarded = tel, true, true
		h.Geo = edge.HeaderGeo{Country: "X-Country"}
	})
	ans, _ := r.do("shop.example.org", "POST", "/v1/orders/8812?token=secret&utm_source=newsletter&utm_campaign=launch", map[string]string{
		"User-Agent": "Mozilla/5.0 (compatible; GPTBot/1.1)", "Referer": "https://news.example.com/item?id=1",
		"X-Forwarded-For": "198.51.100.9", "X-Country": "gb",
	})
	if ans.StatusCode != 201 {
		t.Fatalf("%d", ans.StatusCode)
	}
	// A request for no site is nobody's: not recorded.
	_, _ = r.do("nobody.example.org", "GET", "/", nil)
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if len(cp.records) != 1 {
		t.Fatalf("%d records: %+v", len(cp.records), cp.records)
	}
	got := cp.records[0]
	if got.ServiceEnvID != rt.ServiceEnvID || got.Host != "shop.example.org" || got.Path != "/v1/orders/8812" || got.Route != "/v1/orders/:id" ||
		got.Method != "POST" || got.Status != 201 || got.BytesOut != 7 || got.IP != "198.51.100.9" || got.Country != "GB" ||
		got.BotName != "GPTBot" || got.BotCategory != "ai_crawler" || got.Referrer != "https://news.example.com/item?id=1" ||
		got.UTMSource != "newsletter" || got.UTMCampaign != "launch" || got.Cache != "BYPASS" {
		t.Fatalf("%+v", got)
	}
	if got.MS < 5 || got.TTFBMS < 5 || got.TTFBMS > got.MS+1 {
		t.Fatalf("times: total %d ms, first byte %d ms", got.MS, got.TTFBMS)
	}
	if time.Since(time.UnixMilli(got.TS)) > time.Minute {
		t.Fatalf("time: %d", got.TS)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("the query string reached the record: %s", raw)
	}
	if cp.paths[0] != "/internal/edge/metrics" || cp.paths[1] != "/internal/edge/requests" {
		t.Fatalf("posts: %v", cp.paths)
	}
}

// With the request log off, only the counters are reported.
func TestWithoutTheRequestLogOnlyCountsAreReported(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	cp := &collector{}
	cpSrv := httptest.NewServer(cp)
	defer cpSrv.Close()
	tel := &edge.Telemetry{URL: cpSrv.URL, Token: "a-long-shared-secret"}
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, func(h *edge.Handler) { h.Telemetry = tel })
	_, _ = r.do("a.example.org", "GET", "/", nil)
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(cp.records) != 0 || len(cp.paths) != 1 {
		t.Fatalf("%v %v", cp.paths, cp.records)
	}
}

// Records the control plane could not take are kept for the next report, up to a bound; past it they are counted as
// dropped, and a request is never held up.
func TestRecordsThatCouldNotBeReportedAreKeptUpToABound(t *testing.T) {
	fail := true
	cp := &collector{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail && r.URL.Path == "/internal/edge/requests" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		cp.ServeHTTP(w, r)
	}))
	defer srv.Close()
	tel := &edge.Telemetry{URL: srv.URL, Token: "a-long-shared-secret"}
	id := uuid.New()
	for i := range 7000 {
		tel.AddRecord(requestlog.Record{ServiceEnvID: id, Path: "/", Status: 200 + i%2})
	}
	if err := tel.Flush(context.Background()); err == nil {
		t.Fatal("a failed report was not reported")
	}
	fail = false
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(cp.records) != 7000 || tel.Dropped() != 0 {
		t.Fatalf("%d records, %d dropped", len(cp.records), tel.Dropped())
	}
	for range 60000 {
		tel.AddRecord(requestlog.Record{ServiceEnvID: id})
	}
	if tel.Dropped() != 10000 {
		t.Fatalf("dropped %d, want 10000", tel.Dropped())
	}
}
