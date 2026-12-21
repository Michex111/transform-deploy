package deploy_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestADiskKeepsItsFilesAcrossRedeploysAndDetachingUntilItsDataIsDeleted runs the real command against the real agent and
// real containers: attach a disk, write a file in it through the shell, redeploy, read it back, detach, attach again and
// find it still there, then delete the data and see the volume leave the host.
func TestADiskKeepsItsFilesAcrossRedeploysAndDetachingUntilItsDataIsDeleted(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("real-disk", capacity(4, 8192))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	se := w.serviceEnv("worker")
	volume := agentgw.VolumeName(se.ID)
	app := "transform-" + agentgw.InstanceApp(se.ID, 0)
	network := "transform-net-" + w.org.ID.String()
	t.Cleanup(func() {
		for _, name := range []string{app, app + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own containers
		}
		_ = exec.CommandContext(context.Background(), "docker", "volume", "rm", "-f", volume).Run() //nolint:gosec // this test's own volume
		_ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run()     //nolint:gosec // this test's own network
	})
	tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
	digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, w.lastBuild("worker").ServiceID), "b-1", runnableImage(t, false))
	must(t, err)
	w.finishBuildAs(w.lastBuild("worker").ID, digest)
	if d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
		t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
	}
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	volumeExists := func() bool {
		return exec.CommandContext(context.Background(), "docker", "volume", "inspect", volume).Run() == nil //nolint:gosec // this test's own volume
	}
	redeploy := func() {
		t.Helper()
		before := len(w.deployments("worker"))
		r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/deployments", map[string]any{})
		if r.Status != 202 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		if len(w.deployments("worker")) != before+1 {
			t.Fatalf("no new deployment")
		}
		if d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
			t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
		}
	}

	// The free plan has one small disk; a bigger one is refused with the plan that has it.
	code, _, er := c.run("disk", "attach", "worker", "/data", "5Gi")
	if code != 1 || !strings.Contains(er, "team plan") || volumeExists() {
		t.Fatalf("%d %s", code, er)
	}
	w.setPlan("team")

	// Attach: the service restarts with the volume mounted. Write a file through the shell.
	if code, out, er := c.run("disk", "attach", "worker", "/data", "1Gi"); code != 0 {
		t.Fatalf("%d %s %s\nagent:\n%s", code, out, er, logs.String())
	}
	if !volumeExists() {
		t.Fatal("the volume was not made")
	}
	if code, out, er := c.run("shell", "worker", "--", "sh", "-c", "echo remembered > /data/note && cat /data/note"); code != 0 || out != "remembered\n" {
		t.Fatalf("%d %q %q\nagent:\n%s", code, out, er, logs.String())
	}

	// A redeploy replaces the container; the file is still there.
	redeploy()
	if code, out, er := c.run("shell", "worker", "--", "cat", "/data/note"); code != 0 || out != "remembered\n" {
		t.Fatalf("after a redeploy: %d %q %q\nagent:\n%s", code, out, er, logs.String())
	}

	// The disk's state says where it is, and (once the host has measured it) what it holds.
	code, out, er := c.run("disk", "worker", "--json")
	var st struct {
		Attached  bool
		MountPath string `json:"mount_path"`
		SizeBytes int64  `json:"size_bytes"`
		Host      string
		Driver    string
		Limit     string
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || !st.Attached || st.MountPath != "/data" || st.SizeBytes != 1<<30 || st.Host != "real-disk" || st.Driver != "local" || st.Limit != "soft" {
		t.Fatalf("%d %s %s", code, out, er)
	}
	eventually(t, 90*time.Second, "the host to report what the disk holds", func() bool {
		_, o, _ := c.run("disk", "worker", "--json")
		var u struct {
			UsedBytes *int64 `json:"used_bytes"`
		}
		return json.Unmarshal([]byte(o), &u) == nil && u.UsedBytes != nil && *u.UsedBytes > 0
	})

	// Growing keeps the file; shrinking is refused.
	if code, out, er := c.run("disk", "resize", "worker", "2Gi"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	if code, _, er := c.run("disk", "resize", "worker", "1Gi"); code != 1 || !strings.Contains(er, "larger, not smaller") {
		t.Fatalf("%d %s", code, er)
	}
	if code, out, _ := c.run("shell", "worker", "--", "cat", "/data/note"); code != 0 || out != "remembered\n" {
		t.Fatalf("after growing: %d %q", code, out)
	}

	// Detaching restarts the service without the disk: the path is empty, but the data stays on the host.
	if code, out, er := c.run("disk", "detach", "worker", "--yes"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	if code, _, _ := c.run("shell", "worker", "--", "cat", "/data/note"); code == 0 {
		t.Fatal("the file is visible without the disk")
	}
	if !volumeExists() {
		t.Fatal("detaching deleted the data")
	}
	if _, out, _ := c.run("disk", "worker"); !strings.Contains(out, "detached") || !strings.Contains(out, "The data is kept until") || strings.Contains(out, "(now)") {
		var after, status string
		w.q(`select coalesce(delete_after::text, 'null'), status from volumes where service_env_id = $1 order by created_at desc limit 1`, se.ID).scan(&after, &status)
		t.Fatalf("%s\nvolume: %s %s, deployments: %v", out, status, after, w.deployments("worker"))
	}
	// Attached again, the same file comes back.
	if code, out, er := c.run("disk", "attach", "worker", "/data", "2Gi"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	if code, out, er := c.run("shell", "worker", "--", "cat", "/data/note"); code != 0 || out != "remembered\n" {
		t.Fatalf("after attaching again: %d %q %q", code, out, er)
	}

	// Detach and delete: the volume leaves the host, once the service no longer mounts it.
	if code, out, er := c.run("disk", "detach", "worker", "--delete", "--yes"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	eventually(t, 90*time.Second, "the volume to be removed from the host", func() bool { return !volumeExists() })
	eventually(t, 60*time.Second, "the disk to be gone from the service's state", func() bool {
		_, out, _ := c.run("disk", "worker")
		return strings.Contains(out, "No disk")
	})
	if n := w.count(`select count(*) from service_events where service_env_id = $1 and kind = 'disk.removed'`, se.ID); n != 1 {
		t.Fatalf("%d disk.removed events", n)
	}
}
