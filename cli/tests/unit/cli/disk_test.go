package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const diskPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/disk"

func diskBody(mut func(map[string]any)) map[string]any {
	m := map[string]any{"attached": true, "origin": "override", "mount_path": "/data", "size_bytes": 10 << 30, "used_bytes": 3 << 30,
		"used_at": time.Now().Add(-40 * time.Second).UTC().Format(time.RFC3339), "host": "host-1", "status": "active", "driver": "local", "limit": "soft"}
	if mut != nil {
		mut(m)
	}
	return m
}

func TestDiskShowsSizeUseHostAndWhatTheLimitMeans(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+diskPath, 200, diskBody(nil))
	_, _, _ = r.Run("link")
	code, out, e := r.Run("disk", "api")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "disk", out, "api (production)", "attached", "/data", "10 GiB", "3 GiB (30%), measured 40s ago", "host-1", "override",
		"local volume, soft limit", "cannot move to another")
	if strings.Contains(out, "nearly full") {
		t.Fatalf("a warning with nothing to warn about:\n%s", out)
	}
	code, out, _ = r.Run("disk", "api", "--json")
	var got map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got["host"] != "host-1" {
		t.Fatalf("%d %s", code, out)
	}
}

func TestDiskWarnsWhenNearlyFullAndExplainsADetachedOne(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+diskPath, 200, diskBody(func(m map[string]any) { m["used_bytes"] = 9 << 30; m["warning"] = "nearly_full" }))
	_, _, _ = r.Run("link")
	_, out, _ := r.Run("disk", "api")
	mustContain(t, "nearly full", out, "90%", "nearly full", "transform disk resize api SIZE")

	r2, cp2 := shop(t)
	after := time.Now().Add(6*24*time.Hour + 5*time.Hour).UTC().Format(time.RFC3339)
	cp2.JSON("GET "+diskPath, 200, diskBody(func(m map[string]any) {
		m["attached"] = false
		m["origin"] = nil
		m["delete_after"] = after
	}))
	_, _, _ = r2.Run("link")
	_, out, _ = r2.Run("disk", "api")
	mustContain(t, "detached", out, "detached", "The data is kept until", "in 6d 4h", "transform disk attach api /data 10 GiB")
	if strings.Contains(out, "cannot move") {
		t.Fatalf("a detached disk does not pin the service:\n%s", out)
	}

	r3, cp3 := shop(t)
	cp3.JSON("GET "+diskPath, 200, map[string]any{"attached": false, "driver": "local", "limit": "soft"})
	_, _, _ = r3.Run("link")
	_, out, _ = r3.Run("disk", "api")
	mustContain(t, "none", out, "No disk", "transform disk attach api /data 10Gi")
}

func TestDiskAttachResizeAndDetachGoThroughTheSettings(t *testing.T) {
	r, cp := shop(t)
	var bodies []string
	state := diskBody(func(m map[string]any) { m["attached"] = false; delete(m, "status"); delete(m, "origin") })
	cp.Mux.HandleFunc("GET "+diskPath, func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(state) })
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]any{"push_id": nil, "settings": settingsBody(1, map[string]string{})})
	})
	var deleted int
	cp.Mux.HandleFunc("DELETE "+diskPath, func(w http.ResponseWriter, _ *http.Request) {
		deleted++
		_ = json.NewEncoder(w).Encode(diskBody(func(m map[string]any) { m["attached"] = false; m["status"] = "removing" }))
	})
	_, _, _ = r.Run("link")

	// Attach sets both values at once.
	code, out, e := r.Run("disk", "attach", "api", "/data", "10Gi")
	if code != 0 || len(bodies) != 1 || bodies[0] != `{"set":{"run.disk.mount_path":"/data","run.disk.size":"10Gi"}}` {
		t.Fatalf("%d %s %s %q", code, out, e, bodies)
	}
	// Resize and detach need a disk; attach needs there to be none.
	if code, _, e := r.Run("disk", "resize", "api", "20Gi"); code != 1 || !strings.Contains(e, "has no disk") || len(bodies) != 1 {
		t.Fatalf("%d %s %q", code, e, bodies)
	}
	if code, _, e := r.Run("disk", "detach", "api", "--yes"); code != 1 || !strings.Contains(e, "has no disk") || len(bodies) != 1 {
		t.Fatalf("%d %s %q", code, e, bodies)
	}
	state = diskBody(nil)
	if code, _, e := r.Run("disk", "attach", "api", "/other", "1Gi"); code != 1 || !strings.Contains(e, "already has a disk") || !strings.Contains(e, "transform disk resize api SIZE") || len(bodies) != 1 {
		t.Fatalf("%d %s %q", code, e, bodies)
	}
	if code, _, e := r.Run("disk", "resize", "api", "20Gi"); code != 0 || bodies[1] != `{"set":{"run.disk.size":"20Gi"}}` {
		t.Fatalf("%d %s %q", code, e, bodies)
	}

	// Detach asks first; with no terminal and no --yes it sends nothing.
	if code, _, e := r.Run("disk", "detach", "api"); code != 1 || !strings.Contains(e, "add --yes to confirm") || len(bodies) != 2 {
		t.Fatalf("%d %s %q", code, e, bodies)
	}
	code, out, e = r.Run("disk", "detach", "api", "--yes")
	if code != 0 || len(bodies) != 3 || bodies[2] != `{"unset":["run.disk.mount_path","run.disk.size"]}` || deleted != 0 {
		t.Fatalf("%d %s %s %q %d", code, out, e, bodies, deleted)
	}
	// --delete also removes the data, and says it cannot be undone when it asks.
	r.Env.IsTerminal = func() bool { return true }
	r.Stdin("n\n")
	if code, _, e := r.Run("disk", "detach", "api", "--delete"); code != 1 || !strings.Contains(e, "DELETE ITS DATA") || deleted != 0 || len(bodies) != 3 {
		t.Fatalf("%d %s %d", code, e, deleted)
	}
	r.Env.IsTerminal = nil
	if code, out, e := r.Run("disk", "detach", "api", "--delete", "--yes"); code != 0 || deleted != 1 || len(bodies) != 4 || !strings.Contains(out, "being deleted") {
		t.Fatalf("%d %s %s %d %q", code, out, e, deleted, bodies)
	}
	// Nothing attached but data kept: --delete deletes it without touching the settings.
	state = diskBody(func(m map[string]any) { m["attached"] = false })
	if code, _, e := r.Run("disk", "detach", "api", "--delete", "--yes"); code != 0 || deleted != 2 || len(bodies) != 4 {
		t.Fatalf("%d %s %d %q", code, e, deleted, bodies)
	}
	if code, out, _ := r.Run("disk", "detach", "api", "--yes"); code != 0 || deleted != 2 || !strings.Contains(out, "still kept") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestADiskDeclaredInTheFileIsNotDetachedFromTheCommandLine(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+diskPath, 200, diskBody(func(m map[string]any) { m["origin"] = "transform.yaml" }))
	_, _, _ = r.Run("link")
	code, _, e := r.Run("disk", "detach", "api", "--yes")
	if code != 1 || !strings.Contains(e, "remove run.disk from the file") {
		t.Fatalf("%d %s", code, e)
	}
	if n := len(cp.Requests("PATCH", settingsPath)); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}

func TestDiskRefusesWhatCannotWorkBeforeAskingTheServer(t *testing.T) {
	r, cp := shop(t)
	_, _, _ = r.Run("link")
	for _, args := range [][]string{
		{"disk"}, {"disk", "attach", "api"}, {"disk", "attach", "api", "/data"}, {"disk", "resize", "api"}, {"disk", "detach"}, {"disk", "api", "extra"},
	} {
		if code, _, e := r.Run(args...); code != 2 || e == "" {
			t.Errorf("%v: %d %q", args, code, e)
		}
	}
	if code, _, e := r.Run("disk", "web"); code != 1 || !strings.Contains(e, "static site") {
		t.Fatalf("%d %s", code, e)
	}
	if n := len(cp.Requests("GET", diskPath)) + len(cp.Requests("PATCH", settingsPath)); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}

func TestDiskExplainsAPlanRefusal(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+diskPath, 200, diskBody(func(m map[string]any) { m["attached"] = false }))
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(402)
		_, _ = w.Write([]byte(`{"title":"Plan upgrade required","detail":"disk is not part of the Free plan; the starter plan includes it","code":"plan_required","feature":"disk","required_plan":"starter"}`))
	})
	_, _, _ = r.Run("link")
	code, _, e := r.Run("disk", "attach", "api", "/data", "5Gi")
	if code != 1 || !strings.Contains(e, "disk is not part of the Free plan") || !strings.Contains(e, "starter") {
		t.Fatalf("%d %s", code, e)
	}
}
