package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

const connectPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/connect"

func connectInfo() map[string]any {
	return map[string]any{
		"service": "api", "environment": "production", "type": "container", "deployed": true,
		"url": "https://api-acme.apps.example.com", "port": 8080, "protocol": "http",
		"domains": []any{
			map[string]any{"id": "1", "hostname": "api-acme.apps.example.com", "kind": "platform", "verified": true},
			map[string]any{"id": "2", "hostname": "app.customer.example.org", "kind": "custom", "verified": false,
				"dns": map[string]any{"txt_name": "_transform-challenge.app.customer.example.org", "txt_value": "transform-verify=abc", "cname_target": "edge.example.com"}},
			map[string]any{"id": "3", "hostname": "www.customer.example.org", "kind": "custom", "verified": true, "url": "https://www.customer.example.org"},
		},
		"deploy_hooks":    []any{map[string]any{"id": "h1", "name": "ci", "environment": "production", "hint": "x9f2", "created_at": "2026-01-01T00:00:00Z", "last_used_at": nil}},
		"deploy_hook_url": "https://cp.example.com/hooks/deploy/<token>",
		"snippets": []any{
			map[string]any{"title": "Check that it answers", "command": "curl -i https://api-acme.apps.example.com/"},
			map[string]any{"title": "Follow what it prints", "command": "transform logs api --env production -f"},
		},
	}
}

func TestConnectSaysWhereAServiceIsAndWhatDNSStillNeedsDoing(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+connectPath, 200, connectInfo())
	_, _, _ = r.Run("link")
	code, out, e := r.Run("connect", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "connect", out, "api (production)", "Address:   https://api-acme.apps.example.com", "Listens:   port 8080 (http)",
		"app.customer.example.org  waiting for DNS", "www.customer.example.org  verified",
		"TXT    _transform-challenge.app.customer.example.org    transform-verify=abc", "CNAME  app.customer.example.org    edge.example.com",
		"transform domains verify api app.customer.example.org --env production",
		"ci", "…x9f2", "never used", "/hooks/deploy/<token>", "# Follow what it prints", "transform logs api --env production -f")
	// Only the pending name has DNS instructions, and the platform name is not listed as a domain of its own.
	if strings.Count(out, "To verify") != 1 || strings.Contains(out, "api-acme.apps.example.com  verified") {
		t.Fatalf("%s", out)
	}
}

func TestConnectForAServiceNobodyDeployedYetAndForPeopleWhoCannotSeeHooks(t *testing.T) {
	r, cp := shop(t)
	info := connectInfo()
	info["deployed"], info["url"], info["port"], info["protocol"] = false, nil, nil, nil
	info["domains"], info["deploy_hooks"], info["deploy_hook_url"] = []any{}, nil, nil
	info["snippets"] = []any{}
	cp.JSON("GET "+connectPath, 200, info)
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("connect", "api")
	if code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	mustContain(t, "connect", out, "Address:   none yet: nothing is deployed")
	mustNotContain(t, "connect", out, "Listens", "Deploy hooks", "Commands")

	r2, cp2 := shop(t)
	info = connectInfo()
	info["deploy_hooks"] = []any{}
	cp2.JSON("GET "+connectPath, 200, info)
	_, _, _ = r2.Run("link")
	_, out, _ = r2.Run("connect", "api")
	mustContain(t, "connect", out, "none. Create one with: transform deploy-hooks create NAME --env production")
	_, out, _ = r2.Run("connect", "api", "--json")
	var got struct{ URL, Service string }
	if json.Unmarshal([]byte(out), &got) != nil || got.URL != "https://api-acme.apps.example.com" || got.Service != "api" {
		t.Fatalf("%s", out)
	}
	if code, _, _ := r2.Run("connect"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}
