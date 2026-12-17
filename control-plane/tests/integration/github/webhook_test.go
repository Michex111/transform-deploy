package github_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/githubhook"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

func (w *world) event(ref, before, after string) fakegithub.PushEvent {
	return fakegithub.PushEvent{Installation: w.inst, Repo: w.repo, Ref: ref, Before: before, After: after, Pusher: "dev", Message: "a commit"}
}

func TestPushWebhookFlowsThroughTheQueueToDecisions(t *testing.T) {
	w := newWorld(t)
	head := w.src.Head()
	d := w.push(zero, head)
	if d.Status != http.StatusAccepted || !strings.Contains(d.Body, `"queued"`) {
		t.Fatalf("%d %s", d.Status, d.Body)
	}

	ps := w.settle()
	if len(ps) != 1 || ps[0].Status != "resolved" || ps[0].AfterSha != head || ps[0].DeliveryID != d.ID || ps[0].Pusher != "dev" {
		t.Fatalf("%+v", ps)
	}
	if got := w.outcomes(ps[0]); len(got) != 3 || got["api/production"] != "build" {
		t.Fatalf("%v", got)
	}
	// The resolve job ran and the build jobs were enqueued atomically with the decisions.
	// (River marks the job completed just after the worker returns, so allow it a moment.)
	for i := 0; i < 50 && w.count(`select count(*) from river_job where kind='resolve_push' and state='completed'`) != 1; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if n := w.count(`select count(*) from river_job where kind='resolve_push' and state='completed'`); n != 1 {
		t.Fatalf("%d completed resolve jobs", n)
	}
	if n := w.count(`select count(*) from river_job where kind='build' and state='available'`); n != 3 {
		t.Fatalf("%d build jobs waiting, want 3", n)
	}
	runs := w.gh.CheckRuns("acme/shop")
	if len(runs) != 1 || runs[0].Title != "3 to build" || runs[0].HeadSHA != head {
		t.Fatalf("%+v", runs)
	}
}

func TestRedeliveredWebhooksAreDeduplicated(t *testing.T) {
	w := newWorld(t)
	e := w.event("refs/heads/main", zero, w.src.Head())
	e.DeliveryID = "delivery-0001-abcd"
	first := w.gh.SendPush(w.app.URL, e)
	again := w.gh.SendPush(w.app.URL, e)
	if first.Status != http.StatusAccepted || again.Status != http.StatusOK || !strings.Contains(again.Body, "duplicate") {
		t.Fatalf("first %d %s; again %d %s", first.Status, first.Body, again.Status, again.Body)
	}
	w.settle()
	if n := len(w.pushes()); n != 1 {
		t.Fatalf("%d pushes after a redelivery, want 1", n)
	}
	if n := w.count(`select count(*) from river_job where kind='resolve_push'`); n != 1 {
		t.Fatalf("%d resolve jobs", n)
	}
}

func TestSignatureProtectsTheEndpoint(t *testing.T) {
	w := newWorld(t)
	body, _ := json.Marshal(map[string]any{"ref": "refs/heads/main", "before": zero, "after": w.src.Head(),
		"repository": map[string]any{"id": w.repo.ID}, "installation": map[string]any{"id": w.inst.ID}})
	good := gitprovider.Sign(w.gh.WebhookSecret, body)
	forged := gitprovider.Sign([]byte("not-the-webhook-secret"), body)
	altered := gitprovider.Sign(w.gh.WebhookSecret, append([]byte(nil), body[:len(body)-1]...))

	for name, sig := range map[string]string{
		"missing": "", "wrong secret": forged, "signature of another body": altered,
		"sha1 style": "sha1=" + strings.TrimPrefix(good, "sha256="), "garbage": "sha256=zz",
	} {
		d := w.gh.SendRaw(w.app.URL, "push", "", body, sig)
		if d.Status != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, d.Status, d.Body)
		}
	}
	if len(w.pushes()) != 0 {
		t.Fatal("an unsigned or forged webhook stored a push")
	}
	if ok := w.gh.SendRaw(w.app.URL, "push", "", body, good); ok.Status != http.StatusAccepted {
		t.Fatalf("the correctly signed one: %d %s", ok.Status, ok.Body)
	}
}

func TestMalformedAndOversizedDeliveries(t *testing.T) {
	w := newWorld(t)
	sign := func(b []byte) string { return gitprovider.Sign(w.gh.WebhookSecret, b) }

	send := func(contentType string, body []byte, delivery string) int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, w.app.URL+"/webhooks/github", bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", delivery)
		req.Header.Set("X-Hub-Signature-256", sign(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	valid := map[string]any{"ref": "refs/heads/main", "before": zero, "after": w.src.Head(),
		"repository": map[string]any{"id": w.repo.ID}, "installation": map[string]any{"id": w.inst.ID}}
	with := func(k string, v any) []byte {
		m := map[string]any{}
		for kk, vv := range valid {
			m[kk] = vv
		}
		m[k] = v
		b, _ := json.Marshal(m)
		return b
	}
	for name, tc := range map[string]struct {
		ct       string
		body     []byte
		delivery string
		want     int
	}{
		"form encoded":         {"application/x-www-form-urlencoded", []byte("payload=%7B%7D"), "delivery-aaaa-0001", 415},
		"not json":             {"application/json", []byte("{nope"), "delivery-aaaa-0002", 400},
		"bad after sha":        {"application/json", with("after", "HEAD"), "delivery-aaaa-0003", 400},
		"bad before sha":       {"application/json", with("before", strings.Repeat("g", 40)), "delivery-aaaa-0004", 400},
		"no repository":        {"application/json", with("repository", map[string]any{}), "delivery-aaaa-0005", 400},
		"bad delivery id":      {"application/json", with("ref", "refs/heads/main"), "x", 400},
		"delivery id injected": {"application/json", with("ref", "refs/heads/main"), "abc def; drop table", 400},
		"content type charset": {"application/json; charset=utf-8", with("ref", "refs/heads/main"), "delivery-aaaa-0006", 202},
	} {
		if got := send(tc.ct, tc.body, tc.delivery); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
	// Bigger than GitHub ever sends: refused before it is stored.
	huge := bytes.Repeat([]byte("x"), githubhook.MaxBody+1)
	if got := send("application/json", huge, "delivery-aaaa-9999"); got != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", got)
	}
}

func TestPushesThatCanNeverMatterAreNotStored(t *testing.T) {
	w := newWorld(t)
	head := w.src.Head()
	for name, e := range map[string]fakegithub.PushEvent{
		"tag":            w.event("refs/tags/v1", zero, head),
		"feature branch": w.event("refs/heads/feature/x", zero, head),
		"deleted branch": func() fakegithub.PushEvent { e := w.event("refs/heads/main", head, zero); e.Deleted = true; return e }(),
	} {
		d := w.gh.SendPush(w.app.URL, e)
		if d.Status != http.StatusAccepted || !strings.Contains(d.Body, "ignored") {
			t.Errorf("%s: %d %s", name, d.Status, d.Body)
		}
	}
	// An unknown repository, and an event claiming another installation.
	other := w.gh.AddInstallation("other", "User")
	stranger := w.gh.AddRepo(other, "other/thing", support.NewMonorepo(t))
	for name, e := range map[string]fakegithub.PushEvent{
		"unknown repository":    {Installation: other, Repo: stranger, Ref: "refs/heads/main", Before: zero, After: stranger.HeadSHA()},
		"installation mismatch": {Installation: other, Repo: w.repo, Ref: "refs/heads/main", Before: zero, After: head},
	} {
		d := w.gh.SendPush(w.app.URL, e)
		if d.Status != http.StatusAccepted || !strings.Contains(d.Body, "ignored") {
			t.Errorf("%s: %d %s", name, d.Status, d.Body)
		}
	}
	if n := len(w.pushes()); n != 0 {
		t.Fatalf("%d pushes stored for events that cannot matter", n)
	}
	if n := w.count(`select count(*) from river_job`); n != 0 {
		t.Fatalf("%d jobs enqueued", n)
	}
}

func TestPingAndUnknownEvents(t *testing.T) {
	w := newWorld(t)
	if d := w.gh.Send(w.app.URL, "ping", "", map[string]any{"zen": "Design for failure."}); d.Status != http.StatusOK || !strings.Contains(d.Body, "pong") {
		t.Fatalf("ping %d %s", d.Status, d.Body)
	}
	if d := w.gh.Send(w.app.URL, "star", "", map[string]any{"action": "created"}); d.Status != http.StatusAccepted {
		t.Fatalf("unknown event %d", d.Status)
	}
}

func TestInstallationLifecycleEvents(t *testing.T) {
	w := newWorld(t)
	state := func() (suspended, deleted bool) {
		row, err := w.app.Store.GetInstallationByID(t.Context(), w.proj.InstallationID)
		if err != nil {
			t.Fatal(err)
		}
		return row.SuspendedAt != nil, row.DeletedAt != nil
	}
	send := func(action string, id int64) fakegithub.Delivery {
		return w.gh.Send(w.app.URL, "installation", "", map[string]any{"action": action, "installation": map[string]any{"id": id}})
	}
	if send("suspend", w.inst.ID); true {
		if s, d := state(); !s || d {
			t.Fatalf("after suspend: suspended=%v deleted=%v", s, d)
		}
	}
	// A push arriving while suspended is accepted (GitHub may still deliver it) and then fails cleanly.
	w.push(zero, w.src.Head())
	ps := w.settle()
	if len(ps) != 1 || ps[0].Status != "failed" || ps[0].Error == nil || !strings.Contains(*ps[0].Error, "removed or suspended") {
		t.Fatalf("%+v", ps)
	}
	send("unsuspend", w.inst.ID)
	if s, _ := state(); s {
		t.Fatal("still suspended after unsuspend")
	}
	send("deleted", w.inst.ID)
	if _, d := state(); !d {
		t.Fatal("not deleted")
	}
	// An installation we never bound to an organization is none of the webhook's business.
	if d := send("created", 999999); d.Status != http.StatusAccepted || !strings.Contains(d.Body, "unknown installation") {
		t.Fatalf("%d %s", d.Status, d.Body)
	}
	if d := send("deleted", 0); d.Status != http.StatusBadRequest {
		t.Fatalf("%d", d.Status)
	}
}

// failingJobs makes enqueueing fail, to prove a push is never stored without its job.
type failingJobs struct{}

func (failingJobs) EnqueueResolve(context.Context, pgx.Tx, uuid.UUID) error {
	return errors.New("queue down")
}

func TestAPushIsNeverStoredWithoutItsJob(t *testing.T) {
	w := newWorld(t)
	h := &githubhook.Handler{Secret: w.gh.WebhookSecret, Store: w.app.Store, Jobs: failingJobs{}, Log: w.app.App.Log}
	srv := newServer(t, h)
	d := w.gh.SendPush(srv, w.event("refs/heads/main", zero, w.src.Head()))
	if d.Status != http.StatusInternalServerError {
		t.Fatalf("%d %s (a 5xx is what makes GitHub redeliver)", d.Status, d.Body)
	}
	if n := len(w.pushes()); n != 0 {
		t.Fatalf("%d pushes stored although enqueueing failed", n)
	}
}

func TestConcurrentPushesAllSettle(t *testing.T) {
	w := newWorld(t)
	var heads []string
	for i := range 6 {
		w.src.Write("services/api/main.go", "package main // "+string(rune('a'+i))+"\n")
		heads = append(heads, w.src.Commit("api change"))
	}
	var wg sync.WaitGroup
	for _, h := range heads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d := w.push(zero, h); d.Status != http.StatusAccepted {
				t.Errorf("%d %s", d.Status, d.Body)
			}
		}()
	}
	wg.Wait()
	ps := w.settle()
	if len(ps) != 6 {
		t.Fatalf("%d pushes", len(ps))
	}
	for _, p := range ps {
		if p.Status != "resolved" && p.Status != "ignored" {
			t.Fatalf("push %d is %s: %v", p.Seq, p.Status, p.Error)
		}
	}
}

func TestRapidPushesLeaveExactlyOneBuildPerService(t *testing.T) {
	// Repeated to shake out races between concurrent resolves of one branch.
	for round := range 4 {
		w := newWorld(t)
		w.src.Write("services/api/main.go", "package main // one\n")
		c1 := w.src.Commit("one")
		w.src.Write("services/api/main.go", "package main // two\n")
		c2 := w.src.Commit("two")
		var wg sync.WaitGroup
		for _, c := range []string{c1, c2} {
			wg.Add(1)
			go func() { defer wg.Done(); w.push(zero, c) }()
		}
		wg.Wait()
		w.settle()
		// Whatever the interleaving, only the newest inputs may still be waiting to build.
		rows, err := w.app.Store.Pool.Query(context.Background(), `
			select s.name, count(*) from builds b join services s on s.id=b.service_id
			where b.status='queued' group by s.name`)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for rows.Next() {
			var n string
			var c int
			_ = rows.Scan(&n, &c)
			got[n] = c
		}
		rows.Close()
		if got["api"] != 1 {
			t.Fatalf("round %d: %v queued api builds, want exactly 1 (a stale build survived)", round, got)
		}
		// And it is the build for the push that arrived last (webhook arrival order, not commit order).
		var sha, newest string
		_ = w.app.Store.Pool.QueryRow(context.Background(), `select b.sha from builds b join services s on s.id=b.service_id where s.name='api' and b.status='queued'`).Scan(&sha)
		_ = w.app.Store.Pool.QueryRow(context.Background(), `select after_sha from pushes order by seq desc limit 1`).Scan(&newest)
		if sha != newest {
			t.Fatalf("round %d: the surviving build is for %s, want the newest push's commit %s", round, sha[:8], newest[:8])
		}
	}
}

func TestNoSecretsInWebhookLogs(t *testing.T) {
	w := newWorld(t)
	w.push(zero, w.src.Head())
	w.settle()
	w.gh.SendRaw(w.app.URL, "push", "", []byte(`{"secret":"BODY-CONTENT"}`), "sha256=00")
	logs := w.app.Logs.String()
	for name, s := range map[string]string{
		"webhook secret": string(w.gh.WebhookSecret), "private key": "BEGIN RSA PRIVATE KEY", "installation token": "ghs_",
		"client secret": w.gh.ClientSecret, "payload": "BODY-CONTENT", "signature header": "sha256=",
	} {
		if strings.Contains(logs, s) {
			t.Errorf("logs contain the %s", name)
		}
	}
	if !strings.Contains(logs, "webhook signature rejected") {
		t.Error("a rejected signature should be logged (without detail)")
	}
}
