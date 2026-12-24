package edge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/webstats"
)

func TestTheRouterServesTheInsightsBeaconWhenItIsOn(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("service " + r.URL.Path)) }))
	defer up.Close()
	var mu sync.Mutex
	var got []webstats.Vital
	on := route("on.example.org", up.Listener.Addr().String())
	on.Env = edge.NewEnvConfig(on.ServiceEnvID, map[string]any{"web": &edge.WebPolicy{Insights: true}})
	off := route("off.example.org", up.Listener.Addr().String())
	r := newRig(t, []edge.Route{on, off}, func(h *edge.Handler) {
		h.Beacons = &edge.BeaconStage{Report: func(v webstats.Vital) { mu.Lock(); got = append(got, v); mu.Unlock() }}
	})
	a, body := r.do("on.example.org", "GET", webstats.ScriptPath, nil)
	if a.StatusCode != 200 || !strings.Contains(a.Header.Get("Content-Type"), "javascript") || !strings.Contains(body, webstats.BeaconPath) {
		t.Fatalf("%d %v", a.StatusCode, a.Header)
	}
	if _, body := r.do("off.example.org", "GET", webstats.ScriptPath, nil); body != "service "+webstats.ScriptPath {
		t.Fatalf("off: %q", body)
	}
	post := func(ua, body string) int {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", r.front.URL+webstats.BeaconPath, strings.NewReader(body))
		req.Host = "on.example.org"
		req.Header.Set("User-Agent", ua)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if st := post("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)", `{"p":"/v1/orders/8812","lcp":1800,"cls":0.04}`); st != 204 {
		t.Fatalf("beacon: %d", st)
	}
	_ = post("curl/8", `{"p":"/","lcp":1}`)
	_ = post("Mozilla/5.0 (Windows NT 10.0)", `not json`)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Device != "mobile" || got[0].Route != "/v1/orders/:id" || got[0].Values["lcp"] != 1800 || got[0].ServiceEnvID != on.ServiceEnvID {
		t.Fatalf("%+v", got)
	}
}
