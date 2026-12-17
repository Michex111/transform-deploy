//go:build webdist

package web_test

import (
	"regexp"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/web"
)

// With the real bundle embedded (go test -tags webdist, after make build-web), the page must
// load scripts and styles that the handler actually serves, under its own security policy.
func TestTheEmbeddedBundleLoadsEverythingItNames(t *testing.T) {
	if !web.Built {
		t.Fatal("built with -tags webdist but the bundle is not embedded")
	}
	h := web.Handler(web.Assets())
	index := do(h, "GET", "/orgs/acme/services/x/events")
	if index.Code != 200 {
		t.Fatalf("%d", index.Code)
	}
	body := index.Body.String()
	if !strings.Contains(body, `id="root"`) {
		t.Fatalf("not the app's page: %s", body)
	}
	refs := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(refs) < 2 {
		t.Fatalf("expected a script and a stylesheet, found %d references in %s", len(refs), body)
	}
	for _, m := range refs {
		rec := do(h, "GET", m[1])
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s: %d, %d bytes", m[1], rec.Code, rec.Body.Len())
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s is not cached by content hash", m[1])
		}
	}
	// A page that needs inline script or style would be refused by the policy it is served under.
	if strings.Contains(body, "<script>") || strings.Contains(body, "<style>") || strings.Contains(body, " onclick=") {
		t.Errorf("the index has inline code, which the content security policy forbids: %s", body)
	}
}
