package edge_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"transform-deploy/control-plane/internal/edge"
)

type logSink struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logSink) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logSink) lines() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.b.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}
func (l *logSink) raw() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type rig struct {
	t        *testing.T
	h        *edge.Handler
	front    *httptest.Server
	logs     *logSink
	breakers *edge.Breakers
}

func newRig(t *testing.T, routes []edge.Route, mod func(*edge.Handler)) *rig {
	t.Helper()
	logs := &logSink{}
	table := edge.NewTable(routes...)
	br := &edge.Breakers{Threshold: 3, Cooldown: 200 * time.Millisecond}
	h := &edge.Handler{
		Table: func() *edge.Table { return table }, Log: slog.New(slog.NewJSONHandler(logs, nil)),
		Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, ResponseHeaderTimeout: 300 * time.Millisecond, DisableCompression: true},
		Breakers:  br, Metrics: edge.NewMetrics(prometheus.NewRegistry()),
	}
	if mod != nil {
		mod(h)
	}
	front := httptest.NewServer(h)
	t.Cleanup(front.Close)
	return &rig{t: t, h: h, front: front, logs: logs, breakers: br}
}

// do sends a request to the router with the given Host.
// answer is what the router said (its body is read and closed already).
type answer struct {
	StatusCode int
	Header     http.Header
}

func (r *rig) do(host, method, path string, hdr map[string]string) (*answer, string) {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, r.front.URL+path, nil)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return &answer{resp.StatusCode, resp.Header}, string(b)
}

func route(host, upstream string) edge.Route {
	return edge.Route{Host: host, OrgID: uuid.New(), ServiceEnvID: uuid.New(), Org: "acme", Service: "api", Upstream: upstream}
}

func TestARequestReachesTheServiceItsHostNames(t *testing.T) {
	var got *http.Request
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		w.Header().Set("X-App", "yes")
		w.WriteHeader(201)
		_, _ = fmt.Fprint(w, "hello from api")
	}))
	defer up.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "other") }))
	defer other.Close()
	r := newRig(t, []edge.Route{route("api-acme.apps.example.com", up.Listener.Addr().String()), route("web-acme.apps.example.com", other.Listener.Addr().String())}, nil)

	resp, body := r.do("api-acme.apps.example.com", "GET", "/v1/things?x=1", map[string]string{"X-Forwarded-Host": "evil.example"})
	if resp.StatusCode != 201 || body != "hello from api" || resp.Header.Get("X-App") != "yes" {
		t.Fatalf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
	if got.URL.RequestURI() != "/v1/things?x=1" || got.Host != "api-acme.apps.example.com" {
		t.Fatalf("the application must see the path and the name the client used: %s %s", got.URL.RequestURI(), got.Host)
	}
	if got.Header.Get("X-Forwarded-Host") != "api-acme.apps.example.com" || got.Header.Get("X-Forwarded-Proto") != "http" {
		t.Fatalf("%v", got.Header)
	}
	// Names are matched whatever their case, with or without a port or a trailing dot.
	for _, host := range []string{"API-ACME.apps.example.com", "api-acme.apps.example.com:8443", "api-acme.apps.example.com."} {
		if _, b := r.do(host, "GET", "/", nil); b != "hello from api" {
			t.Errorf("%q -> %q", host, b)
		}
	}
	if _, b := r.do("web-acme.apps.example.com", "GET", "/", nil); b != "other" {
		t.Fatalf("%q", b)
	}
	// Nothing else is served.
	for _, host := range []string{"nobody.apps.example.com", "apps.example.com", "127.0.0.1", "", "api-acme.apps.example.com.evil.com", "[::1]"} {
		if resp, b := r.do(host, "GET", "/", nil); resp.StatusCode != 404 || strings.Contains(b, "hello") {
			t.Errorf("%q -> %d %q", host, resp.StatusCode, b)
		}
	}
}

func TestClientsCannotForgeWhoTheyAre(t *testing.T) {
	var got http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer up.Close()
	forged := map[string]string{"X-Forwarded-For": "6.6.6.6", "Forwarded": "for=6.6.6.6", "X-Forwarded-Proto": "https"}

	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, nil)
	r.do("a.example.org", "GET", "/", forged)
	if xff := got.Get("X-Forwarded-For"); xff != "127.0.0.1" || got.Get("Forwarded") != "" || got.Get("X-Forwarded-Proto") != "http" {
		t.Fatalf("an untrusted router believed the client: %v", got)
	}

	// Behind a load balancer the operator trusts, the chain is kept and extended.
	r = newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, func(h *edge.Handler) { h.TrustForwarded = true })
	r.do("a.example.org", "GET", "/", map[string]string{"X-Forwarded-For": "203.0.113.9", "X-Forwarded-Proto": "https"})
	if xff := got.Get("X-Forwarded-For"); xff != "203.0.113.9, 127.0.0.1" || got.Get("X-Forwarded-Proto") != "https" {
		t.Fatalf("%v", got)
	}
	// ...but not a made-up protocol.
	r.do("a.example.org", "GET", "/", map[string]string{"X-Forwarded-Proto": "javascript"})
	if got.Get("X-Forwarded-Proto") != "http" {
		t.Fatalf("%v", got)
	}
}

func TestEveryRequestHasAnIdThatReachesTheServiceAndTheClient(t *testing.T) {
	var seen string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("X-Request-Id")
		w.Header().Set("X-Request-Id", "set-by-the-application")
	}))
	defer up.Close()
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, nil)

	resp, _ := r.do("a.example.org", "GET", "/", nil)
	id := resp.Header.Get("X-Request-Id")
	if len(id) < 16 || seen != id {
		t.Fatalf("made %q, the service saw %q", id, seen)
	}
	// A well-formed id from the client (or a proxy before us) is kept so a request can be followed.
	resp, _ = r.do("a.example.org", "GET", "/", map[string]string{"X-Request-Id": "trace-1234.abcd"})
	if resp.Header.Get("X-Request-Id") != "trace-1234.abcd" || seen != "trace-1234.abcd" {
		t.Fatalf("%q %q", resp.Header.Get("X-Request-Id"), seen)
	}
	// Anything else would end up in logs: it is replaced.
	for _, bad := range []string{"short", strings.Repeat("a", 65), "has space in it", `quote"d-id-1234`} {
		resp, _ = r.do("a.example.org", "GET", "/", map[string]string{"X-Request-Id": bad})
		if got := resp.Header.Get("X-Request-Id"); got == bad || len(got) < 16 {
			t.Errorf("%q was kept as %q", bad, got)
		}
	}
	// Unknown hosts get one too.
	if resp, _ := r.do("nobody.example.org", "GET", "/", nil); resp.Header.Get("X-Request-Id") == "" {
		t.Fatal("no id on a 404")
	}
}

func TestTheAccessLogHasOneLinePerRequestAndNoSecrets(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418); _, _ = fmt.Fprint(w, "tea") }))
	defer up.Close()
	rt := route("a.example.org", up.Listener.Addr().String())
	r := newRig(t, []edge.Route{rt}, nil)
	r.do("a.example.org", "POST", "/orders?token=SECRET-QUERY-TOKEN", map[string]string{"Authorization": "Bearer SECRET-BEARER", "Cookie": "session=SECRET-COOKIE", "User-Agent": "tester/1.0"})
	r.do("nobody.example.org", "GET", "/x", nil)

	lines := r.logs.lines()
	if len(lines) != 2 {
		t.Fatalf("%d lines: %s", len(lines), r.logs.raw())
	}
	l := lines[0]
	if l["msg"] != "request" || l["status"] != float64(418) || l["method"] != "POST" || l["path"] != "/orders" || l["bytes"] != float64(3) ||
		l["org"] != "acme" || l["service"] != "api" || l["kind"] != "container" || l["upstream"] != up.Listener.Addr().String() || l["host"] != "a.example.org" ||
		l["user_agent"] != "tester/1.0" || l["remote"] != "127.0.0.1" || l["request_id"] == "" || l["service_env_id"] != rt.ServiceEnvID.String() {
		t.Fatalf("%v", l)
	}
	if lines[1]["status"] != float64(404) || lines[1]["kind"] != "unknown" {
		t.Fatalf("%v", lines[1])
	}
	for _, secret := range []string{"SECRET-QUERY-TOKEN", "SECRET-BEARER", "SECRET-COOKIE", "token="} {
		if strings.Contains(r.logs.raw(), secret) {
			t.Fatalf("%q reached the log", secret)
		}
	}
}

func TestAnUpstreamThatIsDownIsNotHammered(t *testing.T) {
	// A port nobody listens on.
	ln, _ := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	dead := ln.Addr().String()
	_ = ln.Close()
	r := newRig(t, []edge.Route{route("a.example.org", dead)}, nil)

	for i := 0; i < 3; i++ { // the threshold
		if resp, _ := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != 502 {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	resp, _ := r.do("a.example.org", "GET", "/", nil)
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("the breaker should be open: %d %v", resp.StatusCode, resp.Header)
	}
	if len(r.breakers.Open()) != 1 {
		t.Fatalf("%v", r.breakers.Open())
	}

	// The service comes back on that address. After the cooldown one request tests it, and then it is used again.
	back, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", dead)
	if err != nil {
		t.Skip("the port was taken in the meantime")
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "back") })}
	go func() { _ = srv.Serve(back) }()
	defer func() { _ = srv.Close() }()
	time.Sleep(250 * time.Millisecond)
	if resp, body := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != 200 || body != "back" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if len(r.breakers.Open()) != 0 {
		t.Fatalf("%v", r.breakers.Open())
	}
}

func TestASlowServiceIsAGatewayTimeoutNotAnOutage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(time.Second) }))
	defer up.Close()
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, nil)
	for i := 0; i < 6; i++ {
		if resp, _ := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != 504 {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	if len(r.breakers.Open()) != 0 {
		t.Fatal("slowness must not open the breaker: the service is up")
	}
}

func TestAnErrorFromTheServiceIsPassedOnAndIsNotAnOutage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }))
	defer up.Close()
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, nil)
	for i := 0; i < 6; i++ {
		if resp, body := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != 500 || !strings.Contains(body, "boom") {
			t.Fatalf("%d %q", resp.StatusCode, body)
		}
	}
	if len(r.breakers.Open()) != 0 {
		t.Fatal("a service that answers 500 is reachable")
	}
}

func TestBodiesAreStreamedAndUpgradesWork(t *testing.T) {
	// A response that is sent in pieces arrives in pieces.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "echo" {
			conn, rw, _ := w.(http.Hijacker).Hijack()
			defer func() { _ = conn.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
			_ = rw.Flush()
			line, _ := bufio.NewReader(rw).ReadString('\n')
			_, _ = rw.WriteString("echo:" + line)
			_ = rw.Flush()
			return
		}
		fl := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "one;")
		fl.Flush()
		time.Sleep(150 * time.Millisecond)
		_, _ = fmt.Fprint(w, "two;")
	}))
	defer up.Close()
	r := newRig(t, []edge.Route{route("a.example.org", up.Listener.Addr().String())}, nil)

	req, _ := http.NewRequestWithContext(context.Background(), "GET", r.front.URL+"/", nil)
	req.Host = "a.example.org"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	first := make([]byte, 4)
	_, _ = io.ReadFull(resp.Body, first)
	if string(first) != "one;" || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("the first piece waited for the second: %q after %v", first, time.Since(start))
	}
	rest, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(rest) != "two;" {
		t.Fatalf("%q", rest)
	}

	// An upgraded connection (websockets) is a pipe both ways.
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", strings.TrimPrefix(r.front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprint(conn, "GET /ws HTTP/1.1\r\nHost: a.example.org\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
	br := bufio.NewReader(conn)
	status, _ := br.ReadString('\n')
	if !strings.Contains(status, "101") {
		t.Fatalf("%q", status)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, _ = fmt.Fprint(conn, "ping\n")
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	echo, _ := br.ReadString('\n')
	if echo != "echo:ping\n" {
		t.Fatalf("%q", echo)
	}
}

func TestRoutesThatMoveAreFollowed(t *testing.T) {
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "a") }))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "b") }))
	defer b.Close()
	var mu sync.RWMutex
	table := edge.NewTable(route("x.example.org", a.Listener.Addr().String()))
	r := newRig(t, nil, func(h *edge.Handler) {
		h.Table = func() *edge.Table { mu.RLock(); defer mu.RUnlock(); return table }
	})
	if _, body := r.do("x.example.org", "GET", "/", nil); body != "a" {
		t.Fatal(body)
	}
	mu.Lock()
	table = edge.NewTable(route("x.example.org", b.Listener.Addr().String()))
	mu.Unlock()
	if _, body := r.do("x.example.org", "GET", "/", nil); body != "b" {
		t.Fatal(body)
	}
	mu.Lock()
	table = edge.NewTable()
	mu.Unlock()
	if resp, _ := r.do("x.example.org", "GET", "/", nil); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}
