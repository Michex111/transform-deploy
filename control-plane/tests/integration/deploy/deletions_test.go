package deploy_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/metricstore"
)

// Deleting a project: confirmed with its name, gone at once for the API and the routers, then its containers are
// removed and its disk deleted from the host, its files and unkeyed rows deleted, and last its rows. Deleting the
// organization: confirmed with its slug, its sandboxes stopped, and everything goes; the slug is free again.
func TestDeletingAProjectAndThenTheOrganizationLeavesNothingBehind(t *testing.T) {
	blobDir := t.TempDir()
	w := newWorld(t, withEnv("CP_BLOB_DIR", blobDir))
	h := w.addHost("host-1", capacity(16, 65536))
	ctx := context.Background()
	w.withDisk(h)
	se := w.serviceEnv("api")
	app := agentgw.InstanceApp(se.ID, 0)
	// Things that have no foreign key to the project: a reading and an archived log file.
	must(t, w.app.App.MetricStore.AppendSamples(ctx, []metricstore.Sample{{ServiceEnvID: se.ID, OrgID: w.org.ID, TS: time.Now(), CPU: 1}}))
	logFile := filepath.Join(blobDir, "logs", w.org.ID.String(), "runtime", se.ID.String(), "2026-12-01.ndjson.gz")
	must(t, os.MkdirAll(filepath.Dir(logFile), 0o700))
	must(t, os.WriteFile(logFile, []byte("x"), 0o600))
	path := "/api/v1/orgs/acme/projects/" + w.proj.ID.String()

	if r := w.dev.Do("POST", path+"/delete", map[string]string{"confirm": "shop"}); r.Status != 403 {
		t.Fatalf("a developer deleted it: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", path+"/delete", map[string]string{"confirm": "acme/shop"}); r.Status != 400 || !strings.Contains(r.Body, "Type the project name, shop, to confirm.") {
		t.Fatalf("not confirmed: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", path+"/delete", map[string]string{"confirm": "shop"}); r.Status != 204 {
		t.Fatalf("delete: %d %s", r.Status, r.Body)
	}
	// Gone at once.
	if r := w.viewer.Do("GET", path, nil); r.Status != 404 {
		t.Fatalf("still there: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", path+"/delete", map[string]string{"confirm": "shop"}); r.Status != 404 {
		t.Fatalf("deleted twice: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from domains d join service_envs se on se.id = d.service_env_id where se.project_id = $1`, w.proj.ID); n > 0 {
		routes, err := w.app.Store.ListRoutes(ctx)
		must(t, err)
		for _, r := range routes {
			if r.ServiceEnvID == se.ID {
				t.Fatalf("the router still has %s", r.Hostname)
			}
		}
	}

	// The task stops the container, then the host deletes the disk.
	must(t, w.app.App.Background.RunOnce(ctx, "deletions"))
	stop := h.next()
	if stop.GetStopContainer().GetApp() != app || !stop.GetStopContainer().GetRemove() {
		t.Fatalf("expected the container's removal, got %v", stop)
	}
	h.accept(stop)
	h.Agent.Reply(stop.RequestId, &pb.CommandResult{Summary: "removed"})
	rm := h.next()
	if rm.GetRemoveVolume().GetName() != agentgw.VolumeName(se.ID) {
		t.Fatalf("expected the disk's removal, got %v", rm)
	}
	// Until the host has deleted it, the rows stay.
	must(t, w.app.App.Background.RunOnce(ctx, "deletions"))
	if n := w.count(`select count(*) from projects where id = $1`, w.proj.ID); n != 1 {
		t.Fatal("the rows went before the disk")
	}
	h.accept(rm)
	h.Agent.Reply(rm.RequestId, &pb.CommandResult{Summary: "removed volume"})
	eventually(t, 30*time.Second, "the disk to be removed", func() bool {
		return w.count(`select count(*) from volumes where service_env_id = $1 and status <> 'removed'`, se.ID) == 0
	})
	must(t, w.app.App.Background.RunOnce(ctx, "deletions"))
	for _, c := range []struct {
		q   string
		arg any
	}{
		{`select count(*) from projects where id = $1`, w.proj.ID},
		{`select count(*) from service_envs where project_id = $1`, w.proj.ID},
		{`select count(*) from service_metrics where service_env_id = $1`, se.ID},
		{`select count(*) from deployments where org_id = $1`, w.org.ID},
	} {
		if n := w.count(c.q, c.arg); n != 0 {
			t.Fatalf("%s: %d", c.q, n)
		}
	}
	if _, err := os.Stat(logFile); !os.IsNotExist(err) {
		t.Fatalf("the log file is still there: %v", err)
	}
	if n := w.count(`select count(*) from audit_log where action = 'project.delete'`); n != 1 {
		t.Fatalf("%d audit entries", n)
	}

	// The organization, with a running sandbox.
	r := w.dev.Do("POST", "/api/v1/orgs/acme/sandboxes", map[string]any{"name": "last", "vcpu": 1, "memory_gb": 1, "timeout_min": 5})
	if r.Status != 201 {
		t.Fatalf("sandbox: %d %s", r.Status, r.Body)
	}
	start := h.next()
	h.succeed(start)
	sbApp := start.GetDeployContainer().GetApp()
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/delete", map[string]string{"confirm": "acme"}); r.Status != 403 {
		t.Fatalf("a developer deleted the organization: %d", r.Status)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/delete", map[string]string{"confirm": "Acme"}); r.Status != 400 || !strings.Contains(r.Body, "Type the team's slug, acme, to confirm.") {
		t.Fatalf("not confirmed: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/delete", map[string]string{"confirm": "acme"}); r.Status != 204 {
		t.Fatalf("delete the organization: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/acme", nil); r.Status != 404 {
		t.Fatalf("still there: %d", r.Status)
	}
	if r := w.owner.Do("GET", "/api/v1/me", nil); strings.Contains(r.Body, `"slug":"acme"`) {
		t.Fatalf("still listed: %s", r.Body)
	}
	must(t, w.app.App.Background.RunOnce(ctx, "deletions"))
	eventually(t, 10*time.Second, "the sandbox to be stopped", func() bool {
		m, err := h.Agent.Next(200 * time.Millisecond)
		return err == nil && m.GetStopContainer().GetApp() == sbApp
	})
	if n := w.count(`select count(*) from orgs where id = $1`, w.org.ID); n != 0 {
		t.Fatal("the organization's row is still there")
	}
	if n := w.count(`select count(*) from sandboxes where org_id = $1`, w.org.ID); n != 0 {
		t.Fatalf("%d sandboxes left", n)
	}
	// The slug is free again.
	if r := w.owner.Do("POST", "/api/v1/orgs", map[string]string{"slug": "acme", "name": "Acme again"}); r.Status != 201 {
		t.Fatalf("the slug: %d %s", r.Status, r.Body)
	}
}
