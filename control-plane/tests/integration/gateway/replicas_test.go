package gateway_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/tests/support"
)

const peerToken = "peer-token-0123456789abcdef0123456789"

// pair is two replicas on one database; the agent is connected to a.
func pair(t *testing.T) (a, b *rig, peerA string) {
	t.Helper()
	optA, urlA := support.WithPeer(t, peerToken)
	optB, _ := support.WithPeer(t, peerToken)
	a = newRig(t, optA)
	b = a.replica(optB)
	return a, b, urlA
}

func TestCommandsReachAnAgentHeldByAnotherReplica(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)
	if !b.gw.Connected(context.Background(), h.Host.ID) {
		t.Fatal("replica b does not see the host as connected")
	}

	// Submitted on b; a's own sweep is 5 seconds away, so a quick delivery proves the peer wake.
	start := time.Now()
	id := b.submit(h, statusCmd("s-abc"))
	cmd := agent.Command(3 * time.Second)
	if cmd.RequestId != id || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", cmd, time.Since(start))
	}
	agent.Reply(id, &pb.CommandAccepted{})
	agent.Reply(id, &pb.CommandResult{Summary: "ok"})
	b.waitStatus(id, "succeeded")
	// The replica that held the session told its observers; the submitter can read the row.
	eventually(t, 5*time.Second, "a's observer", func() bool { return len(a.obs.statuses(id)) > 0 })

	// Cancel from b reaches the agent through a.
	id2 := b.submit(h, statusCmd("s-2"))
	agent.Command(3 * time.Second)
	agent.Reply(id2, &pb.CommandAccepted{})
	b.waitStatus(id2, "accepted")
	if err := b.gw.Cancel(context.Background(), id2); err != nil {
		t.Fatal(err)
	}
	if m := agent.Command(3 * time.Second); m.GetCancel().GetTargetRequestId() != id2 {
		t.Fatalf("%v", m)
	}
}

func TestLogsAreProxiedBetweenReplicas(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)

	ls, err := b.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true, Tail: 5})
	if err != nil {
		t.Fatal(err)
	}
	req := agent.Command(5 * time.Second)
	if req.GetStreamLogs().GetApp() != "s-abc" || req.GetStreamLogs().GetTail() != 5 {
		t.Fatalf("%v", req)
	}
	agent.Reply(req.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDERR, Data: []byte("line one\n"), TsUnixNanos: 7})
	agent.Reply(req.RequestId, &pb.CommandResult{Summary: "done"})
	var got strings.Builder
	var done bool
	for ev := range ls.C {
		if ev.Chunk != nil {
			got.Write(ev.Chunk.Data)
			if ev.Chunk.Stream != pb.LogChunk_STDERR || ev.Chunk.TsUnixNanos != 7 {
				t.Fatalf("%+v", ev.Chunk)
			}
		}
		done = done || (ev.Done != nil && ev.Done.OK)
	}
	if got.String() != "line one\n" || !done {
		t.Fatalf("%q done=%v", got.String(), done)
	}

	// Closing the proxied stream cancels it on the agent.
	ls2, err := b.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	req2 := agent.Command(5 * time.Second)
	ls2.Close()
	if m := agent.Command(5 * time.Second); m.GetCancel().GetTargetRequestId() != req2.RequestId {
		t.Fatalf("%v", m)
	}
}

func TestKickReachesTheHoldingReplica(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)
	b.gw.Kick(context.Background(), h.Host.ID)
	if err, ok := agent.Closed(5 * time.Second); !ok || err == nil {
		t.Fatal("the agent was not disconnected")
	}
}

func TestAnAgentThatMovesReplicasIsHeldByOnlyOne(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	old := a.connect(h)
	id := a.submit(h, statusCmd("s-1"))
	old.Command(3 * time.Second)
	old.Reply(id, &pb.CommandAccepted{})
	a.waitStatus(id, "accepted")

	fresh := b.connect(h) // the same host dials the other replica
	if err, ok := old.Closed(6 * time.Second); !ok || err == nil {
		t.Fatal("the connection on the first replica stayed open")
	}
	time.Sleep(500 * time.Millisecond)
	if a.status(h) != "online" {
		t.Fatalf("the old replica's exit took the host %s", a.status(h))
	}
	a.waitStatus(id, "interrupted")
	// Commands now flow through b, even when submitted on a.
	id2 := a.submit(h, statusCmd("s-2"))
	if fresh.Command(3*time.Second).RequestId != id2 {
		t.Fatal("the command did not reach the agent's new replica")
	}
}

func TestACrashedReplicasHostsAreReaped(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)
	id := a.submit(h, statusCmd("s-1"))
	agent.Command(3 * time.Second)
	agent.Reply(id, &pb.CommandAccepted{})
	a.waitStatus(id, "accepted")

	// The holder stops refreshing its session (it crashed).
	if _, err := a.app.Store.Pool.Exec(context.Background(), `update agent_sessions set heartbeat_at = now() - interval '10 minutes'`); err != nil {
		t.Fatal(err)
	}
	b.gw.Sweep(context.Background())
	if b.status(h) != "offline" {
		t.Fatalf("status %s", b.status(h))
	}
	a.waitStatus(id, "interrupted")
	if ev := b.obs.event(h.Host.ID, "disconnected"); ev == nil || ev.Detail["reason"] != "heartbeat lost" {
		t.Fatalf("%+v", ev)
	}
}

func TestThePeerAPIRequiresItsToken(t *testing.T) {
	a, _, urlA := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)
	post := func(auth string) int {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, urlA+"/internal/v1/kick", bytes.NewBufferString(`{"host_id":"`+h.Host.ID.String()+`"}`))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for _, bad := range []string{"", "Bearer ", "Bearer wrong", "bearer " + peerToken, peerToken, "Bearer " + peerToken + "x"} {
		if got := post(bad); got != http.StatusUnauthorized {
			t.Errorf("%q: %d", bad, got)
		}
	}
	if _, ok := agent.Closed(500 * time.Millisecond); ok {
		t.Fatal("an unauthenticated peer call kicked the agent")
	}
	if got := post("Bearer " + peerToken); got != http.StatusNoContent {
		t.Fatalf("authenticated: %d", got)
	}
	if _, ok := agent.Closed(5 * time.Second); !ok {
		t.Fatal("the authenticated kick did nothing")
	}
	// Not reachable through the public API listener either.
	r := a.app.Anonymous("POST", "/internal/v1/kick", "{}")
	if r.Status != 404 {
		t.Fatalf("peer API exposed on the public listener: %d", r.Status)
	}
}
