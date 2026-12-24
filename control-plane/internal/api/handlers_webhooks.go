package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// Outgoing webhooks of a team: registering an address, turning it on or off, a test ping and the last deliveries.
// The dispatcher that sends events is in webhook_tasks.go; signing and the address guard are internal/webhooks'.

// maxWebhooks is how many webhooks one organization may have.
const maxWebhooks = 10

// webhookSecretName is the name the signing secret is sealed under (internal/secrets binds it to the org).
func webhookSecretName(id uuid.UUID) string { return "webhook:" + id.String() }

func errWebhookNotFound() *Error {
	return titled(errNotFound("webhook_not_found", "This webhook does not exist, or was deleted."), "Webhook not found")
}

// webhookEvents checks the kinds a webhook listens to and removes repeats, keeping the order.
func webhookEvents(in []apigen.WebhookEventKind) ([]string, error) {
	var out []string
	for _, k := range in {
		if !webhooks.Known(webhooks.Kind(k)) {
			return nil, titled(errUnprocessable("bad_events", "Choose at least one event."), "Pick events")
		}
		if !slices.Contains(out, string(k)) {
			out = append(out, string(k))
		}
	}
	if len(out) == 0 {
		return nil, titled(errUnprocessable("bad_events", "Choose at least one event."), "Pick events")
	}
	return out, nil
}

func toWebhookDelivery(d db.WebhookDelivery) apigen.WebhookDelivery {
	out := apigen.WebhookDelivery{Id: d.ID.String(), Event: d.Event, Ms: int(d.Ms), Ok: d.Ok}
	if d.At != nil {
		out.At = *d.At
	}
	if d.Status.Valid {
		v := int(d.Status.Int32)
		out.Status = &v
	}
	return out
}

func toWebhook(h db.Webhook, last *db.WebhookDelivery) apigen.Webhook {
	out := apigen.Webhook{Id: h.ID.String(), Url: h.Url, Enabled: h.Enabled, CreatedAt: h.CreatedAt, SecretHint: h.SecretHint,
		Events: make([]apigen.WebhookEventKind, 0, len(h.Events))}
	for _, e := range h.Events {
		out.Events = append(out.Events, apigen.WebhookEventKind(e))
	}
	if last != nil {
		d := toWebhookDelivery(*last)
		out.LastDelivery = &d
	}
	return out
}

// webhookOf finds one of the organization's webhooks; any id that is not one is the webhook's 404.
func (s *Server) webhookOf(ctx context.Context, org uuid.UUID, rawID string) (db.Webhook, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.Webhook{}, errWebhookNotFound()
	}
	h, err := s.Store.GetWebhook(ctx, db.GetWebhookParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.Webhook{}, errWebhookNotFound()
		}
		return db.Webhook{}, err
	}
	return h, nil
}

func (s *Server) lastDelivery(ctx context.Context, hook uuid.UUID) (*db.WebhookDelivery, error) {
	rows, err := s.Store.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{WebhookID: hook, Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (s *Server) ListWebhooks(ctx context.Context, req apigen.ListWebhooksRequestObject) (apigen.ListWebhooksResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	hooks, err := s.Store.ListWebhooks(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	lasts, err := s.Store.ListLastWebhookDeliveries(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	byHook := make(map[uuid.UUID]*db.WebhookDelivery, len(lasts))
	for i := range lasts {
		byHook[lasts[i].WebhookID] = &lasts[i]
	}
	out := apigen.WebhookList{Items: make([]apigen.Webhook, 0, len(hooks))}
	for _, h := range hooks {
		out.Items = append(out.Items, toWebhook(h, byHook[h.ID]))
	}
	return apigen.ListWebhooks200JSONResponse(out), nil
}

func (s *Server) CreateWebhook(ctx context.Context, req apigen.CreateWebhookRequestObject) (apigen.CreateWebhookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	addr, err := webhooks.CheckURL(req.Body.Url, s.Cfg.Webhooks.AllowPrivate)
	if err != nil {
		return nil, titled(errUnprocessable("bad_url", err.Error()), "Bad URL")
	}
	kinds, err := webhookEvents(req.Body.Events)
	if err != nil {
		return nil, err
	}
	secret, err := webhooks.NewSecret()
	if err != nil {
		return nil, err
	}
	id := uuid.New()
	sealed, err := s.Vault.Seal(ctx, a.Org.ID, uuid.Nil, webhookSecretName(id), []byte(secret))
	if err != nil {
		return nil, err
	}
	var row db.Webhook
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockOrgWebhooks(ctx, a.Org.ID); err != nil {
			return err
		}
		n, err := q.CountWebhooks(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if n >= maxWebhooks {
			return titled(errConflict("webhook_limit", "An organization may have 10 webhooks."), "Limit reached")
		}
		row, err = q.InsertWebhook(ctx, db.InsertWebhookParams{
			ID: id, OrgID: a.Org.ID, Url: addr, Events: kinds, SecretEnc: sealed, SecretHint: secret[len(secret)-4:],
			CreatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: a.P.UserID != uuid.Nil},
		})
		if err != nil {
			return err
		}
		// The address may carry a token in its query, so the audit names the host only.
		return s.audit(ctx, q, a.Org.ID, a.P, "webhook.created", "webhook", id.String(),
			map[string]any{"host": hostOf(addr), "events": kinds})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateWebhook201JSONResponse(apigen.WebhookCreated{Webhook: toWebhook(row, nil), Secret: secret}), nil
}

func (s *Server) UpdateWebhook(ctx context.Context, req apigen.UpdateWebhookRequestObject) (apigen.UpdateWebhookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	h, err := s.webhookOf(ctx, a.Org.ID, req.WebhookId)
	if err != nil {
		return nil, err
	}
	if req.Body.Enabled == nil && req.Body.Events == nil {
		return nil, titled(errUnprocessable("nothing_to_change", "Send enabled, events, or both."), "Nothing to change")
	}
	arg := db.UpdateWebhookParams{OrgID: a.Org.ID, ID: h.ID}
	meta := map[string]any{}
	if req.Body.Events != nil {
		kinds, err := webhookEvents(*req.Body.Events)
		if err != nil {
			return nil, err
		}
		arg.Events, meta["events"] = kinds, kinds
	}
	if req.Body.Enabled != nil {
		arg.Enabled = pgtype.Bool{Bool: *req.Body.Enabled, Valid: true}
		meta["enabled"] = *req.Body.Enabled
	}
	var row db.Webhook
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.UpdateWebhook(ctx, arg); err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errWebhookNotFound()
			}
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "webhook.updated", "webhook", h.ID.String(), meta)
	})
	if err != nil {
		return nil, err
	}
	last, err := s.lastDelivery(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateWebhook200JSONResponse(toWebhook(row, last)), nil
}

func (s *Server) DeleteWebhook(ctx context.Context, req apigen.DeleteWebhookRequestObject) (apigen.DeleteWebhookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	h, err := s.webhookOf(ctx, a.Org.ID, req.WebhookId)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteWebhook(ctx, db.DeleteWebhookParams{OrgID: a.Org.ID, ID: h.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errWebhookNotFound()
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "webhook.deleted", "webhook", h.ID.String(), map[string]any{"host": hostOf(h.Url)})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteWebhook204Response{}, nil
}

func (s *Server) TestWebhook(ctx context.Context, req apigen.TestWebhookRequestObject) (apigen.TestWebhookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	h, err := s.webhookOf(ctx, a.Org.ID, req.WebhookId)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	id := uuid.New()
	body, err := webhooks.Envelope{
		ID: id.String(), Type: webhooks.PingKind, CreatedAt: time.Now().UTC(),
		Org: webhooks.Org{ID: a.Org.ID.String(), Slug: a.Org.Slug}, Data: map[string]any{"webhook_id": h.ID.String()},
	}.Body()
	if err != nil {
		return nil, err
	}
	d, err := s.Store.InsertWebhookDelivery(ctx, db.InsertWebhookDeliveryParams{
		ID: id, WebhookID: h.ID, OrgID: a.Org.ID, Event: webhooks.PingKind, Body: body,
	})
	if err != nil {
		return nil, err
	}
	// A ping is sent once, now, so the person who asked sees the answer; it is not retried.
	d, err = s.attemptDelivery(ctx, h, d, false)
	if err != nil {
		return nil, err
	}
	return apigen.TestWebhook201JSONResponse(toWebhookDelivery(d)), nil
}

func (s *Server) ListWebhookDeliveries(ctx context.Context, req apigen.ListWebhookDeliveriesRequestObject) (apigen.ListWebhookDeliveriesResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	h, err := s.webhookOf(ctx, a.Org.ID, req.WebhookId)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{WebhookID: h.ID, Limit: 10})
	if err != nil {
		return nil, err
	}
	out := apigen.WebhookDeliveryList{Items: make([]apigen.WebhookDelivery, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, toWebhookDelivery(r))
	}
	return apigen.ListWebhookDeliveries200JSONResponse(out), nil
}

// hostOf is the host of a webhook address, for audit and logs (the full address may carry a token).
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// jsonObject decodes a JSON object; an empty value is an empty object.
func jsonObject(raw []byte, v *map[string]any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}
