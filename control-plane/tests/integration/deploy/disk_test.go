package deploy_test

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/store/db"
)

type diskView struct {
	Attached    bool
	Origin      *string
	MountPath   *string `json:"mount_path"`
	SizeBytes   *int64  `json:"size_bytes"`
	UsedBytes   *int64  `json:"used_bytes"`
	Host        *string
	Status      *string
	DeleteAfter *time.Time `json:"delete_after"`
	Warning     *string
	Driver      string
	Limit       string
}

func (w *world) diskPath(service string) string {
	return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv(service).ID.String() + "/disk"
}

func (w *world) diskOf(who *actor) (diskView, int, string) {
	w.t.Helper()
	r := who.Do("GET", w.diskPath("api"), nil)
	var out diskView
	if r.Status == 200 {
		r.JSON(&out)
	}
	return out, r.Status, r.Body
}

func (w *world) volumeOf(service string) (db.Volume, bool) {
	w.t.Helper()
	v, err := w.app.Store.GetLiveVolume(context.Background(), w.serviceEnv(service).ID)
	if err != nil {
		return db.Volume{}, false
	}
	return v, true
}

func (w *world) serviceEventCount(service, kind string) int {
	return w.count(`select count(*) from service_events where service_env_id = $1 and kind = $2`, w.serviceEnv(service).ID, kind)
}

// withDisk runs the api on h, on a plan that has disks, and attaches a 5Gi disk at /data. It returns the deploy command.
func (w *world) withDisk(h *host) *pb.DeployContainer {
	w.t.Helper()
	w.apiRunning(h)
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi"})
	cmd := h.next()
	dc := cmd.GetDeployContainer()
	if dc == nil {
		w.t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	return dc
}

func TestADiskIsAPlanFeatureWithASizeLimitAndNeedsOneInstance(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	patch := func(set map[string]string) (int, string) {
		r := w.dev.Do("PATCH", w.settingsPath("api"), map[string]any{"set": set})
		return r.Status, r.Body
	}
	disk := map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi"}
	// Hobby has one small disk (1Gi): a bigger one needs Pro.
	if st, body := patch(disk); st != 402 || !strings.Contains(body, "plan_required") || !strings.Contains(body, `"required_plan":"team"`) || !strings.Contains(body, `"feature":"disk_gb"`) {
		t.Fatalf("a 5Gi disk on hobby: %d %s", st, body)
	}
	w.setPlan("team")
	// Pro allows disks of up to 20Gi; a bigger one needs the plan above.
	if st, body := patch(map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "21Gi"}); st != 402 || !strings.Contains(body, `"required_plan":"scale"`) {
		t.Fatalf("a 21Gi disk on team: %d %s", st, body)
	}
	// What cannot work is refused with the reason.
	for set, want := range map[string]string{
		"run.disk.mount_path=/proc/x":   "belongs to the container itself",
		"run.disk.mount_path=data":      "not a usable mount path",
		"run.disk.size=500Mi":           "at least 1Gi",
		"run.disk.size=lots":            "not a size",
		"run.disk.mount_path=/data/../": "simplest form",
	} {
		k, v, _ := strings.Cut(set, "=")
		other := map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi"}
		other[k] = v
		if st, body := patch(other); st != 422 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s", set, st, body)
		}
	}
	if st, body := patch(map[string]string{"run.disk.mount_path": "/data"}); st != 422 || !strings.Contains(body, "size") {
		t.Errorf("a disk without a size: %d %s", st, body)
	}
	if st, body := patch(map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "1Gi", "run.instances": "2"}); st != 422 || !strings.Contains(body, "one instance") {
		t.Errorf("a disk with two instances: %d %s", st, body)
	}
	if _, ok := w.volumeOf("api"); ok {
		t.Fatal("a refused disk made a volume")
	}
	if got, st, body := w.diskOf(w.viewer); st != 200 || got.Attached || got.Status != nil || got.Driver != "local" || got.Limit != "soft" {
		t.Fatalf("%d %s", st, body)
	}
}

func TestADiskIsMountedAndItsServiceStaysOnTheHostThatHoldsIt(t *testing.T) {
	w := newWorld(t)
	h1 := w.addHost("host-1", capacity(8, 16384))
	h2 := w.addHost("host-2", capacity(8, 16384))
	dc := w.withDisk(h1)
	se := w.serviceEnv("api")

	// The host is told to mount a volume named after the service environment.
	if len(dc.Volumes) != 1 || dc.Volumes[0].Name != agentgw.VolumeName(se.ID) || dc.Volumes[0].MountPath != "/data" || dc.Volumes[0].SizeBytes != 5<<30 {
		t.Fatalf("%v", dc.Volumes)
	}
	if !strings.HasPrefix(dc.Volumes[0].Name, "transform-vol-") || len(dc.Volumes[0].Name) != len("transform-vol-")+32 {
		t.Fatalf("%q", dc.Volumes[0].Name)
	}
	vol, ok := w.volumeOf("api")
	if !ok || vol.HostID != h1.Host.ID || vol.Status != "active" || vol.DeleteAfter != nil || vol.SizeBytes != 5<<30 {
		t.Fatalf("%+v %v", vol, ok)
	}
	got, st, body := w.diskOf(w.viewer)
	if st != 200 || !got.Attached || got.Host == nil || *got.Host != "host-1" || *got.MountPath != "/data" || *got.SizeBytes != 5<<30 || *got.Origin != "override" {
		t.Fatalf("%d %s", st, body)
	}

	// A redeploy goes to the same host even though the other one is free: the data is there.
	r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/deployments", map[string]any{})
	if r.Status != 202 && r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h1.next()
	if cmd.GetDeployContainer() == nil || len(cmd.GetDeployContainer().Volumes) != 1 {
		t.Fatalf("%v", cmd)
	}
	h2.nothing(200 * time.Millisecond)
	h1.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")

	// If that host goes away the service waits for it, and says why; it does not start empty on the other host.
	h1.disconnect()
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/deployments", map[string]any{}); r.Status != 202 && r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dep := w.lastDeployment("api")
	eventually(t, 15*time.Second, "the deployment to say it waits for the disk's host", func() bool {
		for _, e := range w.events(dep.ID) {
			if strings.HasPrefix(e, "waiting:") && strings.Contains(e, "its disk lives on host host-1 and cannot move") {
				return true
			}
		}
		return false
	})
	h2.nothing(300 * time.Millisecond)
	if n := w.serviceEventCount("api", "disk.host_unavailable"); n != 1 {
		t.Fatalf("%d disk.host_unavailable events", n)
	}
	time.Sleep(time.Second) // the wait is retried every few seconds; it is still one event
	if n := w.serviceEventCount("api", "disk.host_unavailable"); n != 1 {
		t.Fatalf("%d disk.host_unavailable events after retrying", n)
	}
	if d := w.deployments("api"); d[len(d)-1].Status == "failed" {
		t.Fatalf("it gave up at once: %+v", d[len(d)-1])
	}

	// When the host is back, the deployment goes there.
	h1.connect()
	cmd = h1.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatalf("%v", cmd)
	}
	h1.succeed(cmd)
	w.waitStatus(dep.ID, "succeeded")
	h2.nothing(100 * time.Millisecond)
}

func TestAHostWithoutVolumesIsNotGivenAServiceThatNeedsADisk(t *testing.T) {
	w := newWorld(t)
	old := w.addHost("old-agent", capacity(8, 16384), capabilities("container", "logs", "static_site", "metrics", "command", "container_events"))
	w.apiRunning(old)
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "2Gi"})
	dep := w.lastDeployment("api")
	eventually(t, 15*time.Second, "the deployment to say why it waits", func() bool {
		for _, e := range w.events(dep.ID) {
			if strings.Contains(e, "lacks the capabilities this service needs: volumes") {
				return true
			}
		}
		return false
	})
	old.nothing(300 * time.Millisecond)
	if _, ok := w.volumeOf("api"); ok {
		t.Fatal("a volume was recorded for a deployment that never started")
	}
}

func TestADiskCanGrowButNeverShrink(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.withDisk(h)
	// Smaller: refused when asked, with the current size.
	r := w.dev.Do("PATCH", w.settingsPath("api"), map[string]any{"set": map[string]string{"run.disk.size": "2Gi"}})
	if r.Status != 422 || !strings.Contains(r.Body, "larger, not smaller") || !strings.Contains(r.Body, "5Gi") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	before := len(w.deployments("api"))
	// Larger: a new release with the new size; the host is told the new size and keeps the data.
	w.changeSettings(map[string]string{"run.disk.size": "8Gi"})
	cmd := h.next()
	if dc := cmd.GetDeployContainer(); dc == nil || len(dc.Volumes) != 1 || dc.Volumes[0].SizeBytes != 8<<30 {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if len(w.deployments("api")) != before+1 {
		t.Fatalf("%d deployments, had %d", len(w.deployments("api")), before)
	}
	if v, _ := w.volumeOf("api"); v.SizeBytes != 8<<30 {
		t.Fatalf("%d", v.SizeBytes)
	}
	if got, _, _ := w.diskOf(w.viewer); *got.SizeBytes != 8<<30 {
		t.Fatalf("%d", *got.SizeBytes)
	}
	// A release that asks for less than the data was given (here, one made from a stored spec that says so, which no edit
	// can produce) is refused when it starts, and the service keeps running as it was.
	_, err := w.app.Store.Pool.Exec(context.Background(), `update deployments set runtime_spec = jsonb_set(runtime_spec, '{disk_bytes}', '2147483648') where id = $1`, w.serviceEnv("api").CurrentDeploymentID.UUID)
	must(t, err)
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+w.serviceEnv("api").ID.String()+"/deployments", map[string]any{}); r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dep := w.lastDeployment("api")
	got := w.waitStatus(dep.ID, "failed")
	if got.Error == nil || !strings.Contains(*got.Error, "larger, not smaller") {
		t.Fatalf("%+v", got)
	}
	h.nothing(200 * time.Millisecond)
}

func TestADetachedDiskIsKeptForTheRetentionPeriodThenDeletedFromItsHost(t *testing.T) {
	w := newWorld(t, withEnv("CP_DISK_RETENTION", "1h"))
	h := w.addHost("host-1", capacity(8, 16384))
	w.withDisk(h)
	se := w.serviceEnv("api")
	vol, _ := w.volumeOf("api")

	// Detaching redeploys without the volume. The data stays, and the volume says when it goes.
	w.changeSettings(nil, "run.disk.mount_path", "run.disk.size")
	cmd := h.next()
	if dc := cmd.GetDeployContainer(); dc == nil || len(dc.Volumes) != 0 {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	got, _, body := w.diskOf(w.viewer)
	if got.Attached || got.Status == nil || *got.Status != "active" || got.DeleteAfter == nil {
		t.Fatalf("%s", body)
	}
	if d := time.Until(*got.DeleteAfter); d < 50*time.Minute || d > 61*time.Minute {
		t.Fatalf("the data goes in %v, not an hour", d)
	}
	h.nothing(300 * time.Millisecond)

	// Attaching it again within the period brings the same data back, on the same volume, and it is kept for good.
	w.changeSettings(map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi"})
	cmd = h.next()
	if dc := cmd.GetDeployContainer(); dc == nil || len(dc.Volumes) != 1 || dc.Volumes[0].Name != agentgw.VolumeName(se.ID) {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	again, _ := w.volumeOf("api")
	if again.ID != vol.ID || again.DeleteAfter != nil {
		t.Fatalf("%+v", again)
	}

	// Detach again and let the period pass: the host is told to delete the volume, once nothing needs it.
	w.changeSettings(nil, "run.disk.mount_path", "run.disk.size")
	cmd = h.next()
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	h.nothing(200 * time.Millisecond)
	_, err := w.app.Store.Pool.Exec(context.Background(), `update volumes set delete_after = now() - interval '1 second' where id = $1`, vol.ID)
	must(t, err)
	rm := h.next()
	if r := rm.GetRemoveVolume(); r == nil || r.Name != agentgw.VolumeName(se.ID) {
		t.Fatalf("%v", rm)
	}
	if v, _ := w.volumeOf("api"); v.Status != "removing" {
		t.Fatalf("%s", v.Status)
	}
	// The host cannot yet (the container is still stopping): it is asked again later, not given up on.
	h.fail(rm, pb.ErrorCode_INVALID_ARGUMENT, "volume is in use", "")
	eventually(t, 30*time.Second, "the removal to be put back", func() bool {
		v, ok := w.volumeOf("api")
		return ok && v.Status == "active" && v.DeleteAfter != nil && v.DeleteAfter.After(time.Now().Add(5*time.Minute))
	})
	_, err = w.app.Store.Pool.Exec(context.Background(), `update volumes set delete_after = now() - interval '1 second' where id = $1`, vol.ID)
	must(t, err)
	rm = h.next()
	if rm.GetRemoveVolume() == nil {
		t.Fatalf("%v", rm)
	}
	h.accept(rm)
	h.Agent.Reply(rm.RequestId, &pb.CommandResult{Summary: "removed volume"})
	eventually(t, 30*time.Second, "the volume to be marked removed", func() bool {
		_, ok := w.volumeOf("api")
		return !ok
	})
	if n := w.serviceEventCount("api", "disk.removed"); n != 1 {
		t.Fatalf("%d disk.removed events", n)
	}
	if got, _, body := w.diskOf(w.viewer); got.Attached || got.Status != nil {
		t.Fatalf("%s", body)
	}
}

func TestTheDataOfADetachedDiskCanBeDeletedAtOnceButNotWhileItIsAttached(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.withDisk(h)
	del := func(who *actor) (int, string) {
		r := who.Do("DELETE", w.diskPath("api"), nil)
		return r.Status, r.Body
	}
	if st, _ := del(w.dev); st != 403 {
		t.Fatalf("a developer: %d", st)
	}
	if st, body := del(w.owner); st != 409 || !strings.Contains(body, "disk_attached") {
		t.Fatalf("while attached: %d %s", st, body)
	}
	w.changeSettings(nil, "run.disk.mount_path", "run.disk.size")
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if st, body := del(w.owner); st != 200 {
		t.Fatalf("%d %s", st, body)
	}
	rm := h.next()
	if rm.GetRemoveVolume() == nil {
		t.Fatalf("%v", rm)
	}
	h.accept(rm)
	h.Agent.Reply(rm.RequestId, &pb.CommandResult{Summary: "removed volume"})
	eventually(t, 30*time.Second, "the volume to be removed", func() bool { _, ok := w.volumeOf("api"); return !ok })
	if st, body := del(w.owner); st != 404 || !strings.Contains(body, "no_disk") {
		t.Fatalf("with nothing to delete: %d %s", st, body)
	}
}

func TestDeletingAServiceKeepsItsDiskForTheRetentionPeriodAndRestoringBringsItBack(t *testing.T) {
	w := newWorld(t, withEnv("CP_DISK_RETENTION", "2h"))
	h := w.addHost("host-1", capacity(8, 16384))
	w.withDisk(h)
	path := w.lifecyclePath("api", "")
	if r := w.owner.Do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	stopped(t, h)
	v, ok := w.volumeOf("api")
	if !ok || v.DeleteAfter == nil || time.Until(*v.DeleteAfter) < time.Hour+50*time.Minute || time.Until(*v.DeleteAfter) > 2*time.Hour+time.Minute {
		t.Fatalf("%+v", v)
	}
	if r := w.owner.Do("POST", w.lifecyclePath("api", "/restore"), nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if v, _ = w.volumeOf("api"); v.DeleteAfter != nil {
		t.Fatalf("a restored service's disk is still due for deletion: %+v", v)
	}
	cmd := h.next()
	if dc := cmd.GetDeployContainer(); dc == nil || len(dc.Volumes) != 1 {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
}

func TestWhatADiskHoldsIsReportedAndFillingUpIsAnnouncedOnce(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.withDisk(h)
	se := w.serviceEnv("api")
	vol, _ := w.volumeOf("api")
	report := func(used uint64) {
		h.Agent.Reply("", &pb.Metrics{Host: &pb.HostMetrics{}, Containers: []*pb.ContainerMetrics{{
			App: agentgw.AppName(se.ID), Volumes: []*pb.VolumeUsage{{Name: vol.Name, UsedBytes: used}, {Name: "transform-vol-someoneelses", UsedBytes: 1}}}}})
	}
	waitUsed := func(want int64) {
		eventually(t, 10*time.Second, "the usage to be stored", func() bool {
			v, _ := w.volumeOf("api")
			return v.UsedBytes == want
		})
	}
	report(1 << 30)
	waitUsed(1 << 30)
	if got, _, _ := w.diskOf(w.viewer); got.UsedBytes == nil || *got.UsedBytes != 1<<30 || got.Warning != nil {
		t.Fatalf("%+v", got)
	}
	if n := w.serviceEventCount("api", "disk.nearly_full"); n != 0 {
		t.Fatalf("%d", n)
	}
	time.Sleep(5200 * time.Millisecond) // one stored sample per host per five seconds
	report(4_400_000_000)               // 82% of 5Gi
	waitUsed(4_400_000_000)
	if got, _, _ := w.diskOf(w.viewer); got.Warning == nil || *got.Warning != "nearly_full" {
		t.Fatalf("%+v", got)
	}
	if n := w.serviceEventCount("api", "disk.nearly_full"); n != 1 {
		t.Fatalf("%d nearly full events", n)
	}
	time.Sleep(5200 * time.Millisecond)
	report(5 << 30)
	waitUsed(5 << 30)
	if n := w.serviceEventCount("api", "disk.full"); n != 1 {
		t.Fatalf("%d full events", n)
	}
	time.Sleep(5200 * time.Millisecond)
	report(5 << 30) // still full: not announced again
	time.Sleep(300 * time.Millisecond)
	if n, m := w.serviceEventCount("api", "disk.full"), w.serviceEventCount("api", "disk.nearly_full"); n != 1 || m != 1 {
		t.Fatalf("%d full, %d nearly full", n, m)
	}
	var payload string
	w.q(`select payload::text from service_events where service_env_id = $1 and kind = 'disk.full'`, se.ID).scan(&payload)
	if !strings.Contains(payload, `"size_bytes": 5368709120`) && !strings.Contains(payload, `"size_bytes":5368709120`) {
		t.Fatalf("%s", payload)
	}
}
