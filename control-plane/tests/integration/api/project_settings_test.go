package api_test

import (
	"strings"
	"testing"
)

func TestProjectSettingsAndProtectionExceptions(t *testing.T) {
	w := newWorld(t)
	base := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String()
	want(t, w.dev, 403, "PATCH", base, map[string]any{"display_name": "Shop"})
	r := want(t, w.admin, 200, "PATCH", base, map[string]any{"display_name": "  Shop  "})
	if !strings.Contains(r.Body, `"display_name":"Shop"`) || !strings.Contains(r.Body, `"commit_checks":true`) {
		t.Fatal(r.Body)
	}
	// A field left out stays; an empty name goes back to the repository's.
	r = want(t, w.admin, 200, "PATCH", base, map[string]any{"commit_checks": false})
	if !strings.Contains(r.Body, `"display_name":"Shop"`) || !strings.Contains(r.Body, `"commit_checks":false`) {
		t.Fatal(r.Body)
	}
	r = want(t, w.admin, 200, "PATCH", base, map[string]any{"display_name": ""})
	if !strings.Contains(r.Body, `"display_name":null`) {
		t.Fatal(r.Body)
	}

	made := want(t, w.admin, 201, "POST", base+"/protection/bypass", nil)
	if !strings.Contains(made.Body, `"secret":"tfb_`) {
		t.Fatal(made.Body)
	}
	r = want(t, w.admin, 200, "GET", base+"/protection", nil)
	if !strings.Contains(r.Body, `"bypass_set":true`) || strings.Contains(r.Body, "tfb_") {
		t.Fatal(r.Body)
	}
	want(t, w.admin, 204, "DELETE", base+"/protection/bypass", nil)
	want(t, w.dev, 403, "POST", base+"/protection/bypass", nil)
	want(t, w.admin, 422, "PUT", base+"/protection", map[string]any{"mode": "inherit", "trusted_ips": []string{"0.0.0.0/0"}})
	r = want(t, w.admin, 200, "PUT", base+"/protection", map[string]any{"mode": "inherit", "trusted_ips": []string{"203.0.113.7", "10.1.2.3/16"}})
	if !strings.Contains(r.Body, `"203.0.113.7/32"`) || !strings.Contains(r.Body, `"10.1.0.0/16"`) {
		t.Fatal(r.Body)
	}
}
