package deploy_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/tests/support"
)

// running puts the api service on host and returns the name its agent knows it by.
func (w *world) running(h *host) string {
	w.t.Helper()
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	return agentgw.AppName(w.serviceEnv("api").ID)
}

func instanceKinds(rows []timelineRow) []string {
	var out []string
	for _, r := range rows {
		if strings.HasPrefix(r.Kind, "instance.") {
			out = append(out, r.Kind)
		}
	}
	return out
}

func TestWhatHappensToAContainerReachesTheServicesTimeline(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	app := w.running(h)

	for _, ev := range []*pb.ContainerEvent{
		{App: app, Kind: pb.ContainerEvent_CRASHED, ContainerId: "0123456789abcdef0123", ExitCode: 3},
		{App: app, Kind: pb.ContainerEvent_OOM, ContainerId: "0123456789abcdef0123"},
		{App: app, Kind: pb.ContainerEvent_RESTARTED, ContainerId: "0123456789abcdef0123"},
		{App: app, Kind: pb.ContainerEvent_UNHEALTHY, ContainerId: "0123456789abcdef0123"},
	} {
		h.Agent.Reply("", ev)
	}
	eventually(t, 5*time.Second, "four instance events", func() bool { return len(instanceKinds(w.timeline())) == 4 })

	rows := w.timeline()
	if got := strings.Join(instanceKinds(rows), ","); got != "instance.crashed,instance.oom,instance.restarted,instance.unhealthy" {
		t.Fatalf("%s", got)
	}
	for _, r := range rows {
		if !strings.HasPrefix(r.Kind, "instance.") {
			continue
		}
		if r.ActorKind != "system" || !r.HasEnv {
			t.Errorf("%+v", r)
		}
		if msg, _ := r.Payload["message"].(string); msg == "" {
			t.Errorf("%s has no message: %v", r.Kind, r.Payload)
		}
		if id, _ := r.Payload["container_id"].(string); id != "0123456789ab" {
			t.Errorf("%s names container %q, want its first twelve characters", r.Kind, id)
		}
	}
	crash := rows[len(rows)-4]
	if code, _ := crash.Payload["exit_code"].(float64); code != 3 {
		t.Errorf("the crash should carry exit code 3: %v", crash.Payload)
	}
	if _, has := rows[len(rows)-3].Payload["exit_code"]; has {
		t.Errorf("an out-of-memory kill has no exit code to show: %v", rows[len(rows)-3].Payload)
	}
	// The events belong to the service the app name stands for.
	var n int
	w.q(`select count(*) from service_events where org_id = $1 and kind like 'instance.%' and service_env_id = $2`,
		w.org.ID, w.serviceEnv("api").ID).scan(&n)
	if n != 4 {
		t.Errorf("%d of the 4 events are on the api service", n)
	}
}

func TestACrashLoopIsCutToOneEventAndTheNextCountsWhatWasLeftOut(t *testing.T) {
	w := newWorld(t, support.WithEnv("CP_AGENT_EVENT_GAP", "1500ms"))
	h := w.addHost("host-1", capacity(8, 16384))
	app := w.running(h)

	crash := func(suppressed uint32) {
		h.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_CRASHED, ExitCode: 1, Suppressed: suppressed})
	}
	crash(0)
	crash(0)
	crash(4) // the agent had already left out four before these
	crash(0)
	eventually(t, 5*time.Second, "the first crash", func() bool { return len(instanceKinds(w.timeline())) == 1 })
	time.Sleep(300 * time.Millisecond) // the rest were refused, not slow
	if got := instanceKinds(w.timeline()); len(got) != 1 {
		t.Fatalf("a burst left %v", got)
	}
	// Another kind has its own window.
	h.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_OOM})
	eventually(t, 5*time.Second, "an out-of-memory event beside the crash", func() bool { return len(instanceKinds(w.timeline())) == 2 })

	time.Sleep(1600 * time.Millisecond)
	crash(0)
	eventually(t, 5*time.Second, "the crash after the window", func() bool { return len(instanceKinds(w.timeline())) == 3 })
	rows := w.timeline()
	last := rows[len(rows)-1]
	// Two from this side, and the four the agent counted on the refused report: 3 refused + 4.
	if got, _ := last.Payload["suppressed"].(float64); got != 7 {
		raw, _ := json.Marshal(last.Payload)
		t.Fatalf("the event after the burst should say 7 were left out (3 refused here, 4 by the agent): %s", raw)
	}
	if _, has := rows[len(rows)-3].Payload["suppressed"]; has {
		t.Errorf("the first event of a burst has nothing left out: %v", rows[len(rows)-3].Payload)
	}
}

func TestAnAgentCannotReportOnAServiceThatIsNotOnItsHost(t *testing.T) {
	w := newWorld(t)
	h1 := w.addHost("host-1", capacity(8, 16384))
	h2 := w.addHost("host-2", capacity(8, 16384))
	app := w.running(h1)

	// The second host knows (or guesses) the first one's app name.
	h2.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_CRASHED, ExitCode: 9})
	// Names that are not services at all, a kind this control plane has never heard of, and junk.
	for _, name := range []string{"", "s-zzzzzzzzzzzz", "s-0123456789", "s-0123456789abcdef", "nginx", "S-" + app[2:], "s-" + strings.Repeat("a", 12)} {
		h1.Agent.Reply("", &pb.ContainerEvent{App: name, Kind: pb.ContainerEvent_CRASHED})
	}
	h1.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_KIND_UNSPECIFIED})
	h1.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_Kind(99)})
	// Then one that is real, so that seeing it proves the rest were already processed.
	h1.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_RESTARTED})
	eventually(t, 5*time.Second, "the real event", func() bool { return len(instanceKinds(w.timeline())) >= 1 })
	time.Sleep(200 * time.Millisecond)
	if got := instanceKinds(w.timeline()); strings.Join(got, ",") != "instance.restarted" {
		t.Fatalf("only the restart on its own host should be on the timeline, got %v", got)
	}
	// Junk does not cost either host its connection.
	if err, closed := h1.Agent.Closed(100 * time.Millisecond); closed {
		t.Fatalf("host-1 was disconnected: %v", err)
	}
	if err, closed := h2.Agent.Closed(100 * time.Millisecond); closed {
		t.Fatalf("host-2 was disconnected: %v", err)
	}
}
