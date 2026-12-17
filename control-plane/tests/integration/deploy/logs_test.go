package deploy_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

type logAnswer struct {
	Stream  string `json:"stream"`
	Data    string `json:"data"`
	TS      string `json:"ts"`
	Done    bool   `json:"done"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func parseLogLines(t *testing.T, body string) []logAnswer {
	t.Helper()
	var out []logAnswer
	for _, l := range strings.Split(strings.TrimSpace(body), "\n") {
		if l == "" {
			continue
		}
		var a logAnswer
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		out = append(out, a)
	}
	return out
}

func TestTheRunningServicesOutputIsReadFromItsHostLive(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	se := w.serviceEnv("api")
	path := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/logs"

	// A viewer reads; strangers do not, and a bad tail is refused before the host is asked.
	if r := w.outsider.Do("GET", path, nil); r.Status != 404 {
		t.Fatalf("outsider: %d %s", r.Status, r.Body)
	}
	if r := w.app.Anonymous("GET", path, nil); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
	if r := w.viewer.Do("GET", path+"?tail=99999", nil); r.Status != 400 {
		t.Fatalf("tail: %d %s", r.Status, r.Body)
	}
	h.nothing(200 * time.Millisecond)

	type reply struct {
		status      int
		body, ctype string
	}
	done := make(chan reply, 1)
	go func() {
		r := w.viewer.Do("GET", path+"?tail=7&follow=true&since=1700000000", nil)
		done <- reply{r.Status, r.Body, r.Header.Get("Content-Type")}
	}()
	cmd := h.next()
	sl := cmd.GetStreamLogs()
	if sl == nil || sl.App != appName(se.ID) || sl.Tail != 7 || !sl.Follow || sl.SinceUnix != 1700000000 {
		t.Fatalf("%v", cmd)
	}
	h.Agent.Reply(cmd.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDOUT, Data: []byte("listening on 8000\n"), TsUnixNanos: 1_700_000_001_000_000_000})
	h.Agent.Reply(cmd.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDERR, Data: []byte("bad \xff byte\n"), TsUnixNanos: 1_700_000_002_000_000_000})
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "log stream ended"})
	select {
	case got := <-done:
		if got.status != 200 || !strings.HasPrefix(got.ctype, "application/x-ndjson") {
			t.Fatalf("%d %s %s", got.status, got.ctype, got.body)
		}
		lines := parseLogLines(t, got.body)
		if len(lines) != 3 || lines[0].Stream != "stdout" || lines[0].Data != "listening on 8000\n" || lines[0].TS != "2023-11-14T22:13:21Z" ||
			lines[1].Stream != "stderr" || !strings.Contains(lines[1].Data, "�") || !lines[2].Done || !lines[2].OK {
			t.Fatalf("%+v", lines)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the response never ended")
	}

	// The default is the last 100 lines, not following.
	go func() {
		done <- func() reply { r := w.viewer.Do("GET", path, nil); return reply{r.Status, r.Body, ""} }()
	}()
	cmd = h.next()
	if sl := cmd.GetStreamLogs(); sl.Tail != 100 || sl.Follow {
		t.Fatalf("%v", sl)
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandError{Code: pb.ErrorCode_NOT_FOUND, Message: "no such container"})
	got := <-done
	lines := parseLogLines(t, got.body)
	if got.status != 200 || len(lines) != 1 || !lines[0].Done || lines[0].OK || !strings.Contains(lines[0].Message, "no such container") {
		t.Fatalf("%d %+v", got.status, lines)
	}

	// A client that leaves stops the stream on the host.
	go func() { _ = w.viewer.Do("GET", path+"?follow=true", nil) }()
	cmd = h.next()
	h.Agent.Reply(cmd.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDOUT, Data: []byte("x\n"), TsUnixNanos: 1})
	h.disconnect() // the host goes: the stream ends with an answer instead of hanging
	r := w.viewer.Do("GET", path, nil)
	if r.Status != 409 || !strings.Contains(r.Body, "host_offline") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestLogsOfAServiceThatIsNotRunning(t *testing.T) {
	w := newWorld(t, withEnv("CP_SITES_BUCKET", "site-bucket"), withEnv("CP_SITES_REGION", "eu-west-1"), withEnv("CP_SITES_ENDPOINT", "http://s3.test:9000"))
	w.app.App.Deploys.Blob = presigner{}
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	api := w.serviceEnv("api")
	path := "/api/v1/orgs/acme/service-envs/" + api.ID.String() + "/logs"
	if r := w.owner.Do("GET", path, nil); r.Status != 409 || !strings.Contains(r.Body, "not_deployed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	w.finishBuild(w.lastBuild("web").ID)
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("web").ID, "succeeded")
	web := w.serviceEnv("web")
	if r := w.owner.Do("GET", "/api/v1/orgs/acme/service-envs/"+web.ID.String()+"/logs", nil); r.Status != 409 || !strings.Contains(r.Body, "no_logs") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
