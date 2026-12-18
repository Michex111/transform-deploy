package gateway_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
)

func execStart(app string) *pb.ExecStart {
	return &pb.ExecStart{App: app, Command: []string{"/bin/sh"}, Tty: true, Cols: 100, Rows: 30}
}

// drain reads an exec to its end.
func drain(es *agentgw.ExecSession) (out string, done *agentgw.ExecDone) {
	var b strings.Builder
	for ev := range es.C {
		if ev.Output != nil {
			b.Write(ev.Output.Data)
		}
		if ev.Done != nil {
			done = ev.Done
		}
	}
	return b.String(), done
}

func TestACommandInAContainerIsLiveBothWays(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	if _, err := r.gw.OpenExec(context.Background(), h.Host.ID, execStart("s-abc")); !errors.Is(err, agentgw.ErrHostOffline) {
		t.Fatalf("a host that is away: %v", err)
	}
	a := r.connect(h)
	es, err := r.gw.OpenExec(context.Background(), h.Host.ID, execStart("s-abc"))
	if err != nil {
		t.Fatal(err)
	}
	req := a.Command(5 * time.Second)
	st := req.GetExecStart()
	if st.GetApp() != "s-abc" || !st.GetTty() || st.GetCols() != 100 || st.GetRows() != 30 || req.RequestId == "" {
		t.Fatalf("%v", req)
	}

	// What it prints arrives in order, with the stream it came on; what is typed reaches the agent in order.
	a.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDOUT, Data: []byte("$ ")})
	a.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDERR, Data: []byte("warn")})
	for _, want := range []struct {
		data   string
		stream pb.LogChunk_Stream
	}{{"$ ", pb.LogChunk_STDOUT}, {"warn", pb.LogChunk_STDERR}} {
		ev := <-es.C
		if ev.Output == nil || string(ev.Output.Data) != want.data || ev.Output.Stream != want.stream {
			t.Fatalf("%+v", ev)
		}
	}
	ctx := context.Background()
	for _, in := range []string{"ls\n", "pwd\n"} {
		if err := es.Input(ctx, []byte(in), false); err != nil {
			t.Fatal(err)
		}
	}
	if err := es.Resize(ctx, 120, 40); err != nil {
		t.Fatal(err)
	}
	if err := es.Input(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	var got []string
	for range 4 {
		m := a.Command(5 * time.Second)
		switch {
		case m.GetExecInput() != nil:
			if m.GetExecInput().GetTargetRequestId() != req.RequestId {
				t.Fatalf("input for another request: %v", m)
			}
			got = append(got, string(m.GetExecInput().GetData())+map[bool]string{true: "<eof>", false: ""}[m.GetExecInput().GetEof()])
		case m.GetExecResize() != nil:
			if m.GetExecResize().GetCols() != 120 || m.GetExecResize().GetRows() != 40 || m.GetExecResize().GetTargetRequestId() != req.RequestId {
				t.Fatalf("%v", m)
			}
			got = append(got, "resize")
		default:
			t.Fatalf("%v", m)
		}
	}
	if strings.Join(got, "|") != "ls\n|pwd\n|resize|<eof>" {
		t.Fatalf("%v", got)
	}

	a.Reply(req.RequestId, &pb.CommandResult{Summary: "exited with status 7", Detail: &pb.CommandResult_Exec{Exec: &pb.ExecResult{ExitCode: 7}}})
	_, done := drain(es)
	if done == nil || !done.OK || done.ExitCode != 7 {
		t.Fatalf("%+v", done)
	}
	// A shell is not a command: the outbox never held it, so it cannot be replayed to an agent later.
	var n int
	_ = r.app.Store.Pool.QueryRow(ctx, `select count(*) from agent_commands`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d outbox rows for a shell", n)
	}
}

func TestAShellEndsWhenTheAgentRefusesWhenTheClientLeavesOrTheHostGoes(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	ctx := context.Background()

	es, _ := r.gw.OpenExec(ctx, h.Host.ID, execStart("nope"))
	req := a.Command(5 * time.Second)
	a.Reply(req.RequestId, &pb.CommandError{Code: pb.ErrorCode_NOT_FOUND, Message: "no such app"})
	if ev := <-es.C; ev.Done == nil || ev.Done.OK || ev.Done.Code != "NOT_FOUND" || ev.Done.Message != "no such app" {
		t.Fatalf("%+v", ev)
	}

	es2, _ := r.gw.OpenExec(ctx, h.Host.ID, execStart("s-abc"))
	req2 := a.Command(5 * time.Second)
	es2.Close() // the person left: the command is killed
	if c := a.Command(5 * time.Second); c.GetCancel().GetTargetRequestId() != req2.RequestId {
		t.Fatalf("%v", c)
	}
	// Output that arrives after that has nowhere to go and is dropped without harm.
	a.Reply(req2.RequestId, &pb.ExecOutput{Data: []byte("late")})

	es3, _ := r.gw.OpenExec(ctx, h.Host.ID, execStart("s-abc"))
	a.Command(5 * time.Second)
	a.Close()
	_, done := drain(es3)
	if done == nil || done.OK || done.Code != "DISCONNECTED" {
		t.Fatalf("%+v", done)
	}
}

func TestASlowReaderLosesItsShellAndTheCommandIsKilledNotTheHost(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	es, err := r.gw.OpenExec(context.Background(), h.Host.ID, execStart("s-abc"))
	if err != nil {
		t.Fatal(err)
	}
	req := a.Command(5 * time.Second)
	for range 1000 { // far more than the buffer, with nobody reading
		a.Reply(req.RequestId, &pb.ExecOutput{Data: []byte("x")})
	}
	if c := a.Command(10 * time.Second); c.GetCancel().GetTargetRequestId() != req.RequestId {
		t.Fatalf("expected a cancel for the shell, got %v", c)
	}
	_ = es
	if r.status(h) != "online" {
		t.Fatal("a slow reader took the host down")
	}
}

func TestAHostCanOnlyRunAsManyShellsAsTheLimit(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	var open []*agentgw.ExecSession
	var refused error
	for range 70 {
		es, err := r.gw.OpenExec(context.Background(), h.Host.ID, execStart("s-abc"))
		if err != nil {
			refused = err
			break
		}
		open = append(open, es)
		a.Command(5 * time.Second)
	}
	if refused == nil || len(open) != 64 {
		t.Fatalf("%d open, then %v", len(open), refused)
	}
}

func TestAShellOnAHostHeldByAnotherReplicaWorksTheSame(t *testing.T) {
	a, b, _ := pair(t)
	h := a.enroll("web-1")
	agent := a.connect(h)
	ctx := context.Background()

	es, err := b.gw.OpenExec(ctx, h.Host.ID, execStart("s-abc"))
	if err != nil {
		t.Fatal(err)
	}
	req := agent.Command(5 * time.Second)
	if req.GetExecStart().GetApp() != "s-abc" || !req.GetExecStart().GetTty() || req.GetExecStart().GetCols() != 100 {
		t.Fatalf("%v", req)
	}
	agent.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDOUT, Data: []byte("hello ")})
	agent.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDERR, Data: []byte("world")})
	for _, want := range []string{"hello ", "world"} {
		ev := <-es.C
		if ev.Output == nil || string(ev.Output.Data) != want {
			t.Fatalf("%+v", ev)
		}
	}
	// Input and resizes cross too, in the order they were given.
	if err := es.Input(ctx, []byte("echo 1\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := es.Resize(ctx, 90, 33); err != nil {
		t.Fatal(err)
	}
	if err := es.Input(ctx, []byte("exit\n"), true); err != nil {
		t.Fatal(err)
	}
	var got []string
	for range 3 {
		m := agent.Command(5 * time.Second)
		switch {
		case m.GetExecInput() != nil:
			got = append(got, string(m.GetExecInput().GetData())+map[bool]string{true: "<eof>", false: ""}[m.GetExecInput().GetEof()])
		case m.GetExecResize() != nil:
			got = append(got, "resize")
		}
	}
	if strings.Join(got, "|") != "echo 1\n|resize|exit\n<eof>" {
		t.Fatalf("%v", got)
	}
	agent.Reply(req.RequestId, &pb.CommandResult{Summary: "exited", Detail: &pb.CommandResult_Exec{Exec: &pb.ExecResult{ExitCode: 4}}})
	_, done := drain(es)
	if done == nil || !done.OK || done.ExitCode != 4 {
		t.Fatalf("%+v", done)
	}

	// Leaving through the other replica still kills the command on the agent.
	es2, err := b.gw.OpenExec(ctx, h.Host.ID, execStart("s-abc"))
	if err != nil {
		t.Fatal(err)
	}
	req2 := agent.Command(5 * time.Second)
	es2.Close()
	if c := agent.Command(5 * time.Second); c.GetCancel().GetTargetRequestId() != req2.RequestId {
		t.Fatalf("%v", c)
	}

	// An agent's refusal comes back as the same answer.
	es3, _ := b.gw.OpenExec(ctx, h.Host.ID, execStart("nope"))
	req3 := agent.Command(5 * time.Second)
	agent.Reply(req3.RequestId, &pb.CommandError{Code: pb.ErrorCode_INVALID_ARGUMENT, Message: "the container is exited, not running"})
	_, done = drain(es3)
	if done == nil || done.OK || done.Code != "INVALID_ARGUMENT" || !strings.Contains(done.Message, "not running") {
		t.Fatalf("%+v", done)
	}

	// With no session anywhere, there is nothing to reach.
	agent.Close()
	eventually(t, 5*time.Second, "the host to be seen as gone", func() bool { return !b.gw.Connected(ctx, h.Host.ID) })
	if _, err := b.gw.OpenExec(ctx, h.Host.ID, execStart("s-abc")); !errors.Is(err, agentgw.ErrHostOffline) {
		t.Fatalf("%v", err)
	}
}
