package api_test

import (
	"context"
	"errors"
	"net/smtp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/notify"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
	"transform-deploy/control-plane/tests/support"
)

// Among replicas one runs a task at a time: a second runner asking while the first works does nothing and says so
// without an error.
func TestABackgroundTaskRunsOnOneReplicaAtATime(t *testing.T) {
	w := newWorld(t)
	var running, overlapped, runs atomic.Int32
	release := make(chan struct{})
	task := background.Task{Name: "slow", Every: time.Hour, Run: func(ctx context.Context) error {
		if running.Add(1) > 1 {
			overlapped.Add(1)
		}
		runs.Add(1)
		defer running.Add(-1)
		select {
		case <-release:
			return nil
		case <-time.After(10 * time.Second):
			return errors.New("never released") // a second runner got in: fail instead of hanging
		}
	}}
	a := &background.Runner{Pool: w.app.Store.Pool}
	b := &background.Runner{Pool: w.app.Store.Pool}
	a.Add(task)
	b.Add(task)
	ctx := context.Background()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); _ = a.RunOnce(ctx, "slow") }()
	deadline := time.Now().Add(10 * time.Second)
	for running.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	bctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := b.RunOnce(bctx, "slow"); err != nil || runs.Load() != 1 {
		close(release)
		t.Fatalf("a second replica ran the task while the first held it: %v (runs %d)", err, runs.Load())
	}
	close(release)
	wg.Wait()
	if runs.Load() != 1 || overlapped.Load() != 0 {
		t.Fatalf("runs %d, overlapped %d", runs.Load(), overlapped.Load())
	}
	// Once the first is done the lock is free again.
	release = make(chan struct{})
	close(release)
	if err := b.RunOnce(ctx, "slow"); err != nil || runs.Load() != 2 {
		t.Fatalf("after release: %v, runs %d", err, runs.Load())
	}
	if err := b.RunOnce(ctx, "nope"); !errors.Is(err, background.ErrUnknown) {
		t.Fatalf("unknown task: %v", err)
	}
}

// The timeline kinds webhooks share reach the outbox in the same transaction; the others stay on the timeline only, and
// a change that rolls back leaves neither.
func TestSharedTimelineEventsReachTheWebhookOutbox(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	var org uuid.UUID
	if err := w.app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = 'alpha'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	err := w.app.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := events.Record(ctx, q, events.Event{OrgID: org, ServiceEnvID: se, Kind: events.DeployFailed, Actor: events.System,
			Payload: map[string]any{"deployment_id": "d1"}}); err != nil {
			return err
		}
		_, err := events.Record(ctx, q, events.Event{OrgID: org, ServiceEnvID: se, Kind: events.SettingsChanged, Actor: events.System})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var kind string
	var project, env uuid.UUID
	var payload map[string]any
	if err := w.app.Store.Pool.QueryRow(ctx, `select kind, project_id, service_env_id, payload from webhook_outbox where org_id = $1 and kind like 'deploy.%'`, org).
		Scan(&kind, &project, &env, &payload); err != nil {
		t.Fatalf("one outbox row expected: %v", err)
	}
	if kind != "deploy.failed" || project != w.alphaProject || env != se || payload["deployment_id"] != "d1" {
		t.Fatalf("%s %s %s %v", kind, project, env, payload)
	}

	rolled := errors.New("roll back")
	_ = w.app.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := events.Record(ctx, q, events.Event{OrgID: org, Kind: events.DeployStarted, Actor: events.System}); err != nil {
			return err
		}
		return rolled
	})
	var n int
	_ = w.app.Store.Pool.QueryRow(ctx, `select count(*) from webhook_outbox where kind like 'deploy.%'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d outbox rows after a rolled-back change", n)
	}
	// Owners of the other kinds emit them directly; a kind webhooks do not know is refused.
	err = w.app.Store.WithTx(ctx, func(q *db.Queries) error {
		return webhooks.Emit(ctx, q, webhooks.Event{OrgID: org, Kind: webhooks.MemberAdded, Payload: map[string]any{"user": "dana"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := webhooks.Emit(ctx, w.app.Store.Queries, webhooks.Event{OrgID: org, Kind: "org.renamed"}); !errors.Is(err, webhooks.ErrUnknownKind) {
		t.Fatalf("unknown kind: %v", err)
	}
}

// Mail is written to the outbox with the change that causes it, and sent when an SMTP server is configured; a failure
// is counted and retried, never lost.
func TestQueuedMailIsSentAndAFailureIsRetried(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if err := notify.Queue(ctx, w.app.Store.Queries, nil, notify.Message{Kind: notify.KindInvite, To: "dana@example.org", Subject: "Join alpha", Body: "Sign in to accept."}); err != nil {
		t.Fatal(err)
	}
	// Without SMTP nothing is sent: the outbox is the record.
	off := &notify.Sender{Q: w.app.Store.Queries, Send: func(string, smtp.Auth, string, []string, []byte) error {
		t.Fatal("sent without a server")
		return nil
	}}
	if err := off.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	var calls []string
	fail := true
	s := &notify.Sender{Q: w.app.Store.Queries, Mail: config.Mail{SMTPAddr: "smtp.example.org:587", From: "noreply@example.org"},
		Send: func(addr string, _ smtp.Auth, from string, to []string, msg []byte) error {
			calls = append(calls, addr+" "+from+" "+to[0])
			if fail {
				return errors.New("421 try later")
			}
			return nil
		}}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var lastErr *string
	var sent *time.Time
	row := func() {
		t.Helper()
		if err := w.app.Store.Pool.QueryRow(ctx, `select attempts, last_error, sent_at from mail_outbox`).Scan(&attempts, &lastErr, &sent); err != nil {
			t.Fatal(err)
		}
	}
	row()
	if attempts != 1 || lastErr == nil || *lastErr != "421 try later" || sent != nil {
		t.Fatalf("after a failure: %d %v %v", attempts, lastErr, sent)
	}
	fail = false
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	row()
	if attempts != 2 || lastErr != nil || sent == nil || len(calls) != 2 || calls[1] != "smtp.example.org:587 noreply@example.org dana@example.org" {
		t.Fatalf("after sending: %d %v %v %v", attempts, lastErr, sent, calls)
	}
	// Sent mail is not sent again.
	if err := s.RunOnce(ctx); err != nil || len(calls) != 2 {
		t.Fatalf("sent twice: %v %v", err, calls)
	}
}
