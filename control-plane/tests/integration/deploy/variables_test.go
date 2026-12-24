package deploy_test

import (
	"strings"
	"testing"
)

func TestSharedVariablesReachTheServicesOfLinkedProjects(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	if r := w.setEnv("api", w.owner, [3]string{"OWN", "mine", ""}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h.next()
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if r := w.owner.Do("GET", w.envPath("api"), nil); !strings.Contains(r.Body, `"updated_by"`) {
		t.Fatalf("who set it: %s", r.Body)
	}

	// The team's OWN is linked too; the service's own value must still win. Each save restarts the running service,
	// and the second restart waits for the first, so they are made and answered one at a time.
	for _, v := range [][2]string{{"TEAM", "from-team"}, {"OWN", "from-team"}} {
		r := w.owner.Do("PUT", "/api/v1/orgs/acme/shared-env/"+v[0], map[string]any{"value": v[1], "secret": false, "projects": []string{w.proj.ID.String()}})
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		cmd = h.next()
		env := cmd.GetDeployContainer().Env
		if env["TEAM"] != "from-team" || env["OWN"] != "mine" {
			t.Fatalf("after saving %s, shared reaches the service and its own wins: %v / %v", v[0], env["TEAM"], env["OWN"])
		}
		h.succeed(cmd)
		w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	}
	if r := w.owner.Do("GET", w.envPath("api"), nil); !strings.Contains(r.Body, `"shared":[{`) {
		t.Fatal(r.Body)
	}
}
