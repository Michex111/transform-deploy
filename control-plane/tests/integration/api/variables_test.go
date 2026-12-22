package api_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
)

func want(t *testing.T, who *actor, status int, method, path string, body any) *support.Reply {
	t.Helper()
	r := who.Do(method, path, body)
	if r.Status != status {
		t.Fatalf("%s %s as %s: %d, want %d\n%s", method, path, who.Name, r.Status, status, r.Body)
	}
	return r
}

func TestSharedVariablesAreLinkedByProjectAndNeverShowSecrets(t *testing.T) {
	w := newWorld(t)
	project := w.alphaProject.String()
	body := map[string]any{"value": "s3cret-value", "secret": true, "projects": []string{project}}
	want(t, w.dev, 403, "PUT", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", body)
	r := want(t, w.admin, 200, "PUT", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", body)
	if strings.Contains(r.Body, "s3cret-value") || !strings.Contains(r.Body, project) {
		t.Fatal(r.Body)
	}
	list := want(t, w.viewer, 200, "GET", "/api/v1/orgs/alpha/shared-env", nil)
	if strings.Contains(list.Body, "s3cret-value") || !strings.Contains(list.Body, "SHARED_TOKEN") {
		t.Fatal(list.Body)
	}
	// The projects can change without sending the value again; unmasking it cannot.
	want(t, w.admin, 200, "PUT", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", map[string]any{"secret": true, "projects": []string{}})
	want(t, w.admin, 422, "PUT", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", map[string]any{"secret": false, "projects": []string{}})
	want(t, w.admin, 422, "PUT", "/api/v1/orgs/alpha/shared-env/NEW_ONE", map[string]any{"secret": false, "projects": []string{}})
	want(t, w.admin, 422, "PUT", "/api/v1/orgs/alpha/shared-env/PORT", body)
	want(t, w.admin, 404, "PUT", "/api/v1/orgs/alpha/shared-env/X", map[string]any{"value": "1", "secret": false, "projects": []string{"00000000-0000-0000-0000-000000000000"}})
	want(t, w.outsider, 404, "GET", "/api/v1/orgs/alpha/shared-env", nil)
	want(t, w.admin, 204, "DELETE", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", nil)
	want(t, w.admin, 404, "DELETE", "/api/v1/orgs/alpha/shared-env/SHARED_TOKEN", nil)
}
