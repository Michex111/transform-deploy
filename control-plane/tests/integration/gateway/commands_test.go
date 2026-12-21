package gateway_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/tests/support"
)

func TestACommandRunsToCompletion(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)

	id := r.submit(h, statusCmd("s-abc"))
	cmd := a.Command(5 * time.Second)
	if cmd.RequestId != id || cmd.GetContainerStatus().GetApp() != "s-abc" {
		t.Fatalf("%v", cmd)
	}
	a.Reply(id, &pb.CommandAccepted{})
	r.waitStatus(id, "accepted")
	a.Reply(id, &pb.Progress{Phase: "pulling", Detail: "nginx"})
	eventually(t, 5*time.Second, "progress", func() bool { return r.command(id).Progress != nil })
	a.Reply(id, &pb.CommandResult{Summary: "ok", Detail: &pb.CommandResult_Status{Status: &pb.StatusResult{Exists: true, State: "running", Image: "nginx"}}})
	done := r.waitStatus(id, "succeeded")

	var res struct {
		Summary string
		Status  struct {
			Exists bool
			State  string
		}
	}
	if err := json.Unmarshal(done.Result, &res); err != nil || !res.Status.Exists || res.Status.State != "running" {
		t.Fatalf("%s %v", done.Result, err)
	}
	if done.DoneAt == nil || len(done.Payload) != 0 {
		t.Fatalf("done_at=%v payload=%d bytes (it must be erased when the command ends)", done.DoneAt, len(done.Payload))
	}
	eventually(t, 5*time.Second, "observer", func() bool {
		return strings.Join(r.obs.statuses(id), ",") == "accepted,accepted,succeeded"
	})
}

func TestFailuresKeepTheAgentsExplanation(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)

	id := r.submit(h, statusCmd("s-abc"))
	a.Command(5 * time.Second)
	a.Reply(id, &pb.CommandAccepted{})
	a.Reply(id, &pb.CommandError{Code: pb.ErrorCode_HEALTH_CHECK_FAILED, Message: "never became healthy", Detail: "last log line"})
	c := r.waitStatus(id, "failed")
	var e map[string]string
	_ = json.Unmarshal(c.Error, &e)
	if e["code"] != "HEALTH_CHECK_FAILED" || e["message"] != "never became healthy" || e["detail"] != "last log line" {
		t.Fatalf("%s", c.Error)
	}

	// A cancelled command is not a failure.
	id2 := r.submit(h, statusCmd("s-abc"))
	a.Command(5 * time.Second)
	a.Reply(id2, &pb.CommandError{Code: pb.ErrorCode_CANCELLED, Message: "cancelled"})
	r.waitStatus(id2, "canceled")

	// An oversized explanation is bounded, not stored whole.
	id3 := r.submit(h, statusCmd("s-abc"))
	a.Command(5 * time.Second)
	a.Reply(id3, &pb.CommandError{Code: pb.ErrorCode_INTERNAL, Message: "x", Detail: strings.Repeat("d", 1<<20)})
	c3 := r.waitStatus(id3, "failed")
	if len(c3.Error) > 20<<10 {
		t.Fatalf("stored %d bytes of error detail", len(c3.Error))
	}
}

func TestAnAgentCannotAnswerAnotherHostsCommand(t *testing.T) {
	r := newRig(t)
	victim, attacker := r.enroll("victim"), r.enroll("attacker")
	va, aa := r.connect(victim), r.connect(attacker)

	id := r.submit(victim, statusCmd("s-abc"))
	va.Command(5 * time.Second)
	va.Reply(id, &pb.CommandAccepted{})
	r.waitStatus(id, "accepted")

	aa.Reply(id, &pb.CommandResult{Summary: "forged success"})
	aa.Reply(id, &pb.CommandError{Code: pb.ErrorCode_INTERNAL, Message: "forged failure"})
	aa.Reply(id, &pb.Progress{Phase: "forged"})
	// Prove the forged replies were processed (and ignored) before looking.
	other := r.submit(attacker, statusCmd("s-x"))
	aa.Command(5 * time.Second)
	aa.Reply(other, &pb.CommandResult{Summary: "real"})
	r.waitStatus(other, "succeeded")

	c := r.command(id)
	if c.Status != "accepted" || c.Result != nil || c.Error != nil || c.Progress != nil {
		t.Fatalf("another host changed the command: %+v", c)
	}
}

func TestReplayedAndStrayRepliesDoNothing(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	id := r.submit(h, statusCmd("s-abc"))
	a.Command(5 * time.Second)
	a.Reply(id, &pb.CommandAccepted{})
	a.Reply(id, &pb.CommandResult{Summary: "first"})
	r.waitStatus(id, "succeeded")

	a.Reply(id, &pb.CommandError{Code: pb.ErrorCode_INTERNAL, Message: "late contradiction"})
	a.Reply("c-does-not-exist", &pb.CommandResult{Summary: "stray"})
	a.Reply("", &pb.CommandResult{Summary: "no id"})
	a.Send(&pb.AgentMessage{Payload: &pb.AgentMessage_Hello{Hello: &pb.Hello{AgentId: "someone-else"}}})
	// Still healthy and still the same outcome.
	id2 := r.submit(h, statusCmd("s-abc"))
	a.Command(5 * time.Second)
	a.Reply(id2, &pb.CommandResult{Summary: "second"})
	r.waitStatus(id2, "succeeded")
	if c := r.command(id); c.Status != "succeeded" || c.Error != nil {
		t.Fatalf("%+v", c)
	}
}

func TestOnlyCommandsGoInTheOutbox(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	for name, m := range map[string]*pb.ControlMessage{
		"ack":    {Payload: &pb.ControlMessage_Ack{Ack: &pb.Ack{}}},
		"cancel": {Payload: &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: "x"}}},
		"logs":   {Payload: &pb.ControlMessage_StreamLogs{StreamLogs: &pb.StreamLogs{App: "x"}}},
		"empty":  {},
	} {
		if _, err := r.gw.Submit(context.Background(), h.Host.ID, m, time.Time{}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	big := &pb.ControlMessage{Payload: &pb.ControlMessage_DeployContainer{DeployContainer: &pb.DeployContainer{App: "a", Image: strings.Repeat("x", 600<<10)}}}
	if _, err := r.gw.Submit(context.Background(), h.Host.ID, big, time.Time{}); err == nil {
		t.Error("an oversized command was accepted")
	}
	if _, err := r.gw.Submit(context.Background(), [16]byte{1}, statusCmd("x"), time.Time{}); err == nil {
		t.Error("a command for an unknown host was accepted")
	}
}

func TestSecretsInCommandsAreSealedAtRestAndErasedAfter(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	const secret = "hunter2-very-secret-value"
	id := r.submit(h, &pb.ControlMessage{Payload: &pb.ControlMessage_DeployContainer{DeployContainer: &pb.DeployContainer{
		App: "s-abc", Image: "nginx", Env: map[string]string{"DATABASE_URL": secret}, SecretKeys: []string{"DATABASE_URL"}}}})

	c := r.command(id)
	if len(c.Payload) == 0 || strings.Contains(string(c.Payload), secret) || strings.Contains(string(c.Payload), "DATABASE_URL") {
		t.Fatal("the payload is not sealed")
	}
	// ...but it is delivered intact.
	a := r.connect(h)
	cmd := a.Command(5 * time.Second)
	if cmd.GetDeployContainer().GetEnv()["DATABASE_URL"] != secret {
		t.Fatalf("delivered %v", cmd)
	}
	a.Reply(id, &pb.CommandAccepted{})
	a.Reply(id, &pb.CommandResult{Summary: "deployed"})
	done := r.waitStatus(id, "succeeded")
	if len(done.Payload) != 0 {
		t.Fatal("the payload survived the command")
	}
	// A payload that was tampered with is refused, not delivered. (Offline, so nothing races the edit.)
	a.Close()
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })
	id2 := r.submit(h, statusCmd("s-other"))
	if _, err := r.app.Store.Pool.Exec(context.Background(), `update agent_commands set payload = '\xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef' where request_id = $1`, id2); err != nil {
		t.Fatal(err)
	}
	b := r.connect(h)
	c2 := r.waitStatus(id2, "failed")
	if !strings.Contains(string(c2.Error), "UNDELIVERABLE") {
		t.Fatalf("%s", c2.Error)
	}
	if m, err := b.Next(500 * time.Millisecond); err == nil {
		t.Fatalf("a tampered command reached the agent: %v", m)
	}
}

func TestCommandsWaitForTheHostAndSurviveDisconnects(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")

	// Queued while offline, delivered in order on connect.
	ids := []string{r.submit(h, statusCmd("s-1")), r.submit(h, statusCmd("s-2")), r.submit(h, statusCmd("s-3"))}
	a := r.connect(h)
	for i, id := range ids {
		cmd := a.Command(5 * time.Second)
		if cmd.RequestId != id {
			t.Fatalf("command %d: got %s, want %s (order must be kept)", i, cmd.RequestId, id)
		}
	}
	// First one gets accepted and then the connection dies: interrupted, never resent.
	a.Reply(ids[0], &pb.CommandAccepted{})
	r.waitStatus(ids[0], "accepted")
	a.Close()
	r.waitStatus(ids[0], "interrupted")
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })

	// The other two were sent but never accepted: they go again, unchanged, after reconnecting.
	b := r.connect(h)
	got := []string{b.Command(5 * time.Second).RequestId, b.Command(5 * time.Second).RequestId}
	if got[0] != ids[1] || got[1] != ids[2] {
		t.Fatalf("redelivered %v, want %v", got, ids[1:])
	}
	if c := r.command(ids[1]); c.Attempts != 2 {
		t.Fatalf("attempts %d", c.Attempts)
	}
	if r.command(ids[0]).Status != "interrupted" {
		t.Fatal("an interrupted command came back to life")
	}
	// And nothing else arrives.
	if m, err := b.Next(500 * time.Millisecond); err == nil {
		t.Fatalf("unexpected message %v", m)
	}
}

func TestACommandIsSentToOneConnectionOnlyOnce(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	var ids []string
	for range 20 {
		ids = append(ids, r.submit(h, statusCmd("s-x")))
	}
	seen := map[string]int{}
	for range 20 {
		seen[a.Command(5*time.Second).RequestId]++
	}
	for _, id := range ids {
		if seen[id] != 1 {
			t.Fatalf("%s delivered %d times", id, seen[id])
		}
	}
	// Wakes and sweeps must not resend what is already sent.
	for range 5 {
		r.gw.Wake(context.Background(), h.Host.ID)
	}
	if m, err := a.Next(1500 * time.Millisecond); err == nil {
		t.Fatalf("resent %v", m)
	}
}

func TestCommandsExpireIfNobodyDeliversThem(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	id, err := r.gw.Submit(context.Background(), h.Host.ID, statusCmd("s-1"), time.Now().Add(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	r.gw.Sweep(context.Background())
	if c := r.command(id); c.Status != "expired" || len(c.Payload) != 0 {
		t.Fatalf("%+v", c)
	}
	// An expired command is not delivered when the host finally connects.
	a := r.connect(h)
	if m, err := a.Next(700 * time.Millisecond); err == nil {
		t.Fatalf("delivered %v", m)
	}
}

func TestCancellingCommands(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")

	t.Run("a pending command never goes out", func(t *testing.T) {
		id := r.submit(h, statusCmd("s-1"))
		if err := r.gw.Cancel(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		if c := r.command(id); c.Status != "canceled" || len(c.Payload) != 0 {
			t.Fatalf("%+v", c)
		}
		a := r.connect(h)
		if m, err := a.Next(700 * time.Millisecond); err == nil {
			t.Fatalf("delivered %v", m)
		}
		a.Close()
		eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })
	})
	t.Run("a running command is cancelled on the agent", func(t *testing.T) {
		a := r.connect(h)
		id := r.submit(h, statusCmd("s-2"))
		a.Command(5 * time.Second)
		a.Reply(id, &pb.CommandAccepted{})
		r.waitStatus(id, "accepted")
		if err := r.gw.Cancel(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		m := a.Command(5 * time.Second)
		if m.GetCancel().GetTargetRequestId() != id || m.RequestId == "" {
			t.Fatalf("%v", m)
		}
		a.Reply(id, &pb.CommandError{Code: pb.ErrorCode_CANCELLED, Message: "cancelled"})
		r.waitStatus(id, "canceled")
	})
	t.Run("cancelling a finished or unknown command", func(t *testing.T) {
		if err := r.gw.Cancel(context.Background(), "c-nope"); err == nil {
			t.Fatal("unknown command cancelled without error")
		}
	})
}

func TestASilentAgentIsDisconnected(t *testing.T) {
	r := newRig(t, support.WithEnv("CP_AGENT_HEARTBEAT_TIMEOUT", "5s"))
	h := r.enroll("web-1")
	a := r.connect(h)
	id := r.submit(h, statusCmd("s-1"))
	a.Command(5 * time.Second)
	a.Reply(id, &pb.CommandAccepted{})
	r.waitStatus(id, "accepted")

	// Heartbeats keep it alive well past the timeout...
	for range 4 {
		time.Sleep(2 * time.Second)
		a.Reply("", &pb.Heartbeat{UnixMs: time.Now().UnixMilli()})
	}
	if r.status(h) != "online" {
		t.Fatalf("a heartbeating agent went %s", r.status(h))
	}
	// ...and silence ends it.
	if err, ok := a.Closed(12 * time.Second); !ok || code(err) != codes.DeadlineExceeded {
		t.Fatalf("closed=%v err=%v", ok, err)
	}
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })
	r.waitStatus(id, "interrupted")
}

func TestANewConnectionReplacesTheOldOne(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	old := r.connect(h)
	id := r.submit(h, statusCmd("s-1"))
	old.Command(5 * time.Second)
	old.Reply(id, &pb.CommandAccepted{})
	r.waitStatus(id, "accepted")

	fresh := r.connect(h) // the agent restarted; the old stream is still open server-side
	if err, ok := old.Closed(10 * time.Second); !ok || err == nil {
		t.Fatal("the old connection stayed open")
	}
	// The new connection owns the host: the old one's exit must not take it offline.
	time.Sleep(500 * time.Millisecond)
	if r.status(h) != "online" {
		t.Fatalf("status %s after replacing a connection", r.status(h))
	}
	r.waitStatus(id, "interrupted") // the old connection's work died with it
	id2 := r.submit(h, statusCmd("s-2"))
	if fresh.Command(5*time.Second).RequestId != id2 {
		t.Fatal("the new connection did not get the new command")
	}
}

// Sleep, wake and snapshot are outbox commands like the others, and what the agent answers about them is kept.
func TestSleepWakeAndSnapshotGoThroughTheOutboxAndKeepTheirResults(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)

	sleep := r.submit(h, &pb.ControlMessage{Payload: &pb.ControlMessage_SleepContainer{SleepContainer: &pb.SleepContainer{App: "s-abc"}}})
	if c := a.Command(5 * time.Second); c.GetSleepContainer().GetApp() != "s-abc" {
		t.Fatalf("%v", c)
	}
	a.Reply(sleep, &pb.CommandResult{Summary: "asleep"})
	if c := r.waitStatus(sleep, "succeeded"); r.command(sleep).Kind != "sleep_container" {
		t.Fatalf("%s", c.Kind)
	}

	wake := r.submit(h, &pb.ControlMessage{Payload: &pb.ControlMessage_WakeContainer{WakeContainer: &pb.WakeContainer{App: "s-abc"}}})
	a.Command(5 * time.Second)
	a.Reply(wake, &pb.CommandResult{Summary: "awake", Detail: &pb.CommandResult_Wake{Wake: &pb.WakeResult{WakeMs: 42}}})
	done := r.waitStatus(wake, "succeeded")
	var res struct {
		Wake struct {
			WakeMs int `json:"wake_ms"`
		}
	}
	if err := json.Unmarshal(done.Result, &res); err != nil || res.Wake.WakeMs != 42 {
		t.Fatalf("%s %v", done.Result, err)
	}

	snap := r.submit(h, &pb.ControlMessage{Payload: &pb.ControlMessage_SnapshotContainer{SnapshotContainer: &pb.SnapshotContainer{App: "x-abc", Image: "registry/org/snap:1", RegistryAuth: "c2VjcmV0"}}})
	a.Command(5 * time.Second)
	a.Reply(snap, &pb.CommandResult{Detail: &pb.CommandResult_Snapshot{Snapshot: &pb.SnapshotResult{SizeBytes: 1 << 20, Digest: "sha256:abc"}}})
	done = r.waitStatus(snap, "succeeded")
	var sres struct {
		Snapshot struct {
			SizeBytes int64 `json:"size_bytes"`
			Digest    string
		}
	}
	if err := json.Unmarshal(done.Result, &sres); err != nil || sres.Snapshot.SizeBytes != 1<<20 || sres.Snapshot.Digest != "sha256:abc" {
		t.Fatalf("%s %v", done.Result, err)
	}
	if len(done.Payload) != 0 {
		t.Fatal("a snapshot's registry credential outlived its command")
	}
}
