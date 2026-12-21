// Package webhooks delivers an organization's events to the endpoints it registered. This file is the write side every
// owner of an event uses: Emit puts the event in the outbox, in the caller's transaction, and the dispatcher (Phase 31)
// delivers it later, so a slow or failing endpoint never holds up the change that caused the event.
package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
)

// Kind is an event a webhook can subscribe to (the API's WebhookEventKind).
type Kind string

// The kinds, in the API's order.
const (
	DeployStarted     Kind = "deploy.started"
	DeploySucceeded   Kind = "deploy.succeeded"
	DeployFailed      Kind = "deploy.failed"
	InstanceRestarted Kind = "instance.restarted"
	ServiceSleeping   Kind = "service.sleeping"
	ServiceWoke       Kind = "service.woke"
	AlertFired        Kind = "alert.fired"
	AlertResolved     Kind = "alert.resolved"
	UsageThreshold    Kind = "usage.threshold"
	MemberAdded       Kind = "member.added"
	MemberRemoved     Kind = "member.removed"
)

// Kinds lists every kind, in the API's order.
var Kinds = []Kind{DeployStarted, DeploySucceeded, DeployFailed, InstanceRestarted, ServiceSleeping, ServiceWoke,
	AlertFired, AlertResolved, UsageThreshold, MemberAdded, MemberRemoved}

// Known reports whether k is a webhook kind.
func Known(k Kind) bool { return slices.Contains(Kinds, k) }

// FromTimeline reports whether a timeline event kind is also a webhook kind; events.Record copies those into the outbox.
func FromTimeline(kind string) bool {
	switch Kind(kind) {
	case DeployStarted, DeploySucceeded, DeployFailed, InstanceRestarted, AlertFired:
		return true
	}
	return false
}

// Event is one thing to deliver.
type Event struct {
	OrgID        uuid.UUID
	Kind         Kind
	ProjectID    uuid.UUID
	ServiceEnvID uuid.UUID
	// Payload is sent to the organization's own endpoints: ids, names and short messages, never secrets.
	Payload map[string]any
}

// Writer is the part of the generated queries Emit needs; *db.Queries satisfies it.
type Writer interface {
	InsertWebhookOutbox(ctx context.Context, arg db.InsertWebhookOutboxParams) error
}

// ErrUnknownKind is a programming error: the kind is not one webhooks can subscribe to.
var ErrUnknownKind = errors.New("webhooks: unknown kind")

// MaxPayloadBytes bounds one event's payload.
const MaxPayloadBytes = 4 << 10

// Emit puts e in the outbox. Call it with the queries of the transaction that makes the change.
func Emit(ctx context.Context, w Writer, e Event) error {
	if !Known(e.Kind) {
		return fmt.Errorf("%w: %q", ErrUnknownKind, e.Kind)
	}
	if e.OrgID == uuid.Nil {
		return errors.New("webhooks: an event needs an organization")
	}
	payload := e.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("webhooks: payload: %w", err)
	}
	if len(raw) > MaxPayloadBytes {
		return fmt.Errorf("webhooks: payload of %d bytes is too large", len(raw))
	}
	return w.InsertWebhookOutbox(ctx, db.InsertWebhookOutboxParams{
		OrgID: e.OrgID, Kind: string(e.Kind), Payload: raw,
		ProjectID:    uuid.NullUUID{UUID: e.ProjectID, Valid: e.ProjectID != uuid.Nil},
		ServiceEnvID: uuid.NullUUID{UUID: e.ServiceEnvID, Valid: e.ServiceEnvID != uuid.Nil},
	})
}
