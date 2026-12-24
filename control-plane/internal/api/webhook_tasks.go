package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/notify"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// The webhook pipeline: events are written to webhook_outbox in the transaction that causes them (webhooks.Emit, and
// events.Record for the kinds the timeline shares). DispatchWebhooks turns each into one delivery per enabled webhook
// that listens to its kind, and queues the mail people asked for (failed deployments, fired alerts), all in one
// transaction; DeliverWebhooks sends what is due, retrying with backoff; PruneWebhooks forgets old deliveries.

const (
	webhookBatch       = 100             // outbox rows turned into deliveries per transaction
	webhookSendBatch   = 50              // deliveries claimed at once
	webhookConcurrency = 8               // deliveries in flight at once
	webhookLease       = 2 * time.Minute // how long a claimed delivery is held before another run may retry it
	webhookKeep        = 30 * 24 * time.Hour
	outboxKeep         = 7 * 24 * time.Hour
)

// webhookBackoff is the wait after each failed attempt; a delivery is tried len(webhookBackoff)+1 times.
var webhookBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// RegisterWebhookTasks adds the periodic webhook work.
func (s *Server) RegisterWebhookTasks(r *background.Runner) {
	r.Add(background.Task{Name: "webhook-dispatch", Every: 5 * time.Second, Run: s.RunWebhooks})
	r.Add(background.Task{Name: "webhook-prune", Every: time.Hour, Run: s.PruneWebhooks})
}

// RunWebhooks dispatches new events and sends what is due.
func (s *Server) RunWebhooks(ctx context.Context) error {
	return errors.Join(s.DispatchWebhooks(ctx), s.DeliverWebhooks(ctx))
}

// DispatchWebhooks turns every undispatched outbox event into deliveries and mail.
func (s *Server) DispatchWebhooks(ctx context.Context) error {
	for range 50 { // at most 5000 events a run; the next run continues
		n, err := s.dispatchBatch(ctx)
		if err != nil || n < webhookBatch {
			return err
		}
	}
	return nil
}

func (s *Server) dispatchBatch(ctx context.Context) (int, error) {
	var n int
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		rows, err := q.ClaimWebhookOutbox(ctx, webhookBatch)
		if err != nil {
			return err
		}
		n = len(rows)
		orgs := map[uuid.UUID]db.Org{}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
			org, ok := orgs[row.OrgID]
			if !ok {
				if org, err = q.GetOrg(ctx, row.OrgID); err != nil {
					return err
				}
				orgs[row.OrgID] = org
			}
			if err := s.fanOut(ctx, q, org, row); err != nil {
				return err
			}
			if err := s.mailForEvent(ctx, q, org, row); err != nil {
				return err
			}
		}
		if len(ids) == 0 {
			return nil
		}
		return q.MarkWebhookOutboxDispatched(ctx, ids)
	})
	return n, err
}

// fanOut writes one due delivery of row for each enabled webhook of the organization that listens to its kind.
func (s *Server) fanOut(ctx context.Context, q *db.Queries, org db.Org, row db.WebhookOutbox) error {
	hooks, err := q.ListSubscribedWebhooks(ctx, db.ListSubscribedWebhooksParams{OrgID: org.ID, Kind: row.Kind, At: row.CreatedAt})
	if err != nil || len(hooks) == 0 {
		return err
	}
	data := map[string]any{}
	if err := jsonObject(row.Payload, &data); err != nil {
		return err
	}
	if row.ProjectID.Valid {
		data["project_id"] = row.ProjectID.UUID.String()
	}
	if row.ServiceEnvID.Valid {
		data["service_env_id"] = row.ServiceEnvID.UUID.String()
	}
	now := time.Now().UTC()
	for _, h := range hooks {
		id := uuid.New()
		body, err := webhooks.Envelope{ID: id.String(), Type: row.Kind, CreatedAt: row.CreatedAt.UTC(),
			Org: webhooks.Org{ID: org.ID.String(), Slug: org.Slug}, Data: data}.Body()
		if err != nil {
			return err
		}
		outbox := row.ID
		if _, err := q.InsertWebhookDelivery(ctx, db.InsertWebhookDeliveryParams{
			ID: id, WebhookID: h.ID, OrgID: org.ID, OutboxID: &outbox, Event: row.Kind, Body: body, NextAttemptAt: &now,
		}); err != nil {
			return err
		}
	}
	return nil
}

// mailForEvent queues the e-mail members asked for about row: a failed deployment or a fired alert, to every member
// whose notification preferences turn that e-mail on.
func (s *Server) mailForEvent(ctx context.Context, q *db.Queries, org db.Org, row db.WebhookOutbox) error {
	var kind, subject, body string
	payload := map[string]any{}
	if err := jsonObject(row.Payload, &payload); err != nil {
		return err
	}
	text := func(k string) string { v, _ := payload[k].(string); return v }
	link := s.Cfg.Origin() + "/" + org.Slug
	switch webhooks.Kind(row.Kind) {
	case webhooks.DeployFailed:
		kind = notify.KindDeployFailed
		where := org.Name
		if row.ServiceEnvID.Valid {
			d, err := q.GetServiceEnvDetail(ctx, row.ServiceEnvID.UUID)
			switch {
			case err == nil:
				where = fmt.Sprintf("%s / %s (%s)", d.ProjectName, d.ServiceName, d.EnvironmentName)
				link += "/p/" + d.ProjectID.String() + "/s/" + d.ID.String() + "/deployments"
				if id := text("deployment_id"); id != "" {
					link += "/" + id
				}
			case !errors.Is(store.NotFound(err), store.ErrNotFound):
				return err
			}
		}
		subject = "Deployment failed: " + where
		body = "A deployment of " + where + " failed."
	case webhooks.AlertFired:
		kind = notify.KindAlertFired
		name := text("name")
		if name == "" {
			name = "an alert"
		}
		subject = "Alert fired: " + name
		body = "The alert " + name + " in " + org.Name + " fired."
		link += "/observability/alerts"
	default:
		return nil
	}
	if m := text("message"); m != "" {
		body += "\n\n" + m
	}
	body += "\n\n" + link + "\n\nChange which e-mail you get in " + s.Cfg.Origin() + "/account/notifications.\n"
	people, err := q.ListOrgMemberEmails(ctx, org.ID)
	if err != nil {
		return err
	}
	for _, p := range people {
		if p.Email == nil {
			continue
		}
		prefs, err := s.NotificationPrefsOf(ctx, q, p.ID)
		if err != nil {
			return err
		}
		want := prefs.Prefs.DeployFailed.Email
		if kind == notify.KindAlertFired {
			want = prefs.Prefs.AlertFired.Email
		}
		if !want {
			continue
		}
		if err := notify.Queue(ctx, q, s.Log, notify.Message{OrgID: org.ID, Kind: kind, To: *p.Email, Subject: oneLine(subject), Body: body}); err != nil && !errors.Is(err, notify.ErrBadAddress) {
			return err
		}
	}
	return nil
}

// oneLine keeps a subject on one line and of a sane length.
func oneLine(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' {
			r = ' '
		}
		out = append(out, r)
		if len(out) >= 200 {
			break
		}
	}
	return string(out)
}

// DeliverWebhooks sends every delivery that is due.
func (s *Server) DeliverWebhooks(ctx context.Context) error {
	if s.Vault == nil {
		return nil // no webhook can exist without the vault
	}
	for range 20 {
		claimed, err := s.Store.ClaimDueWebhookDeliveries(ctx, db.ClaimDueWebhookDeliveriesParams{
			Lease: pgtype.Interval{Microseconds: webhookLease.Microseconds(), Valid: true}, Max: webhookSendBatch,
		})
		if err != nil {
			return err
		}
		var (
			wg   sync.WaitGroup
			mu   sync.Mutex
			errs []error
			sem  = make(chan struct{}, webhookConcurrency)
		)
		for _, d := range claimed {
			wg.Add(1)
			sem <- struct{}{}
			go func(d db.WebhookDelivery) {
				defer func() { <-sem; wg.Done() }()
				if err := s.deliverOne(ctx, d); err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			}(d)
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil || len(claimed) < webhookSendBatch {
			return err
		}
	}
	return nil
}

func (s *Server) deliverOne(ctx context.Context, d db.WebhookDelivery) error {
	h, err := s.Store.GetWebhookByID(ctx, d.WebhookID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil // deleted with its deliveries
		}
		return err
	}
	if !h.Enabled {
		msg := "the webhook is turned off"
		return s.Store.FinishWebhookDelivery(ctx, db.FinishWebhookDeliveryParams{ID: d.ID, LastError: &msg})
	}
	_, err = s.attemptDelivery(ctx, h, d, true)
	return err
}

// attemptDelivery sends d to h once and records the attempt. With retry, a failure is tried again later until the
// attempts run out.
func (s *Server) attemptDelivery(ctx context.Context, h db.Webhook, d db.WebhookDelivery, retry bool) (db.WebhookDelivery, error) {
	secret, err := s.Vault.Open(ctx, h.OrgID, uuid.Nil, webhookSecretName(h.ID), h.SecretEnc)
	if err != nil {
		return d, fmt.Errorf("webhook %s: open signing secret: %w", h.ID, err)
	}
	res := webhooks.Send(ctx, s.webhookClient(), h.Url, string(secret), d.ID.String(), d.Event, d.Body)
	now := time.Now().UTC()
	arg := db.RecordWebhookAttemptParams{ID: d.ID, At: &now, Ms: int32(min(res.Took.Milliseconds(), 1<<30)), Ok: res.OK} //nolint:gosec // bounded
	if res.Status != 0 {
		arg.Status = pgtype.Int4{Int32: int32(res.Status), Valid: true} //nolint:gosec // an HTTP status
	}
	if res.Err != "" {
		arg.LastError = &res.Err
	}
	if !res.OK && retry && int(d.Attempts) < len(webhookBackoff) {
		next := now.Add(webhookBackoff[d.Attempts])
		arg.NextAttemptAt = &next
	}
	// The send is done; recording it must not be lost to a caller that went away meanwhile.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.RecordWebhookAttempt(rctx, arg); err != nil {
		return d, err
	}
	if res.OK {
		s.Log.DebugContext(ctx, "webhook delivered", "webhook", h.ID, "delivery", d.ID, "event", d.Event, "status", res.Status)
	} else {
		s.Log.InfoContext(ctx, "webhook delivery failed", "webhook", h.ID, "delivery", d.ID, "event", d.Event,
			"status", res.Status, "error", res.Err, "retry", arg.NextAttemptAt != nil)
	}
	d.Attempts++
	d.At, d.Status, d.Ms, d.Ok, d.LastError, d.NextAttemptAt = arg.At, arg.Status, arg.Ms, arg.Ok, arg.LastError, arg.NextAttemptAt
	return d, nil
}

// PruneWebhooks forgets finished deliveries after 30 days and dispatched outbox events after 7.
func (s *Server) PruneWebhooks(ctx context.Context) error {
	now := time.Now()
	_, err1 := s.Store.PruneWebhookDeliveries(ctx, now.Add(-webhookKeep))
	_, err2 := s.Store.PruneWebhookOutbox(ctx, ptrTime(now.Add(-outboxKeep)))
	return errors.Join(err1, err2)
}
