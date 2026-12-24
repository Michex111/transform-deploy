package cli_test

import (
	"strings"
	"testing"
	"time"
)

func TestProtectionLinksAreMintedForAHost(t *testing.T) {
	r, cp, _ := lifeShop(t)
	path := "/api/v1/orgs/acme/projects/" + projID + "/protection/links"
	link := "https://api-staging-acme.apps.example.com/?_transform_link=abc.def"
	cp.JSON("POST "+path, 201, map[string]any{"url": link, "expires_at": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)})
	_, _, _ = r.Run("link")

	code, out, e := r.Run("protection", "link", "https://api-staging-acme.apps.example.com/", "--hours", "48")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "link", out, "Anyone with this link can open api-staging-acme.apps.example.com", link, "revokes every link")
	if body := cp.Requests("POST", path)[0].Body; !strings.Contains(body, `"host":"api-staging-acme.apps.example.com"`) || !strings.Contains(body, `"hours":48`) {
		t.Fatalf("%s", body)
	}
	if _, out, _ = r.Run("protection", "link", "api-staging-acme.apps.example.com", "--json"); !strings.Contains(out, `"expires_at"`) {
		t.Fatalf("%s", out)
	}
	for _, args := range [][]string{{"protection"}, {"protection", "link"}, {"protection", "frob", "x"}, {"protection", "link", "h", "--hours", "0"}, {"protection", "link", "h", "--hours", "721"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}
