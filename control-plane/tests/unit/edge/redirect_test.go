package edge_test

import (
	"testing"

	"transform-deploy/control-plane/internal/edge"
)

func TestARedirectingHostnameSendsEveryRequestToItsTarget(t *testing.T) {
	r := newRig(t, []edge.Route{
		{Host: "www.example.org", RedirectTo: "example.org", Upstream: "127.0.0.1:1"},
	}, nil)
	res, _ := r.do("www.example.org", "GET", "/a/b?c=1", nil)
	if res.StatusCode != 308 || res.Header.Get("Location") != "http://example.org/a/b?c=1" {
		t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Location"))
	}
}
