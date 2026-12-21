package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// Kind names what happened. Kinds are dotted, lower case: <subject>.<what happened>.
type Kind string

// Kinds in use. Later phases add their own next to the code that records them.
const (
	DeployStarted    Kind = "deploy.started"
	DeploySucceeded  Kind = "deploy.succeeded"
	DeployFailed     Kind = "deploy.failed"
	DeployCanceled   Kind = "deploy.canceled"
	DeploySkipped    Kind = "deploy.skipped"
	PlanChanged      Kind = "org.plan_changed"
	OrgSuspended     Kind = "org.suspended"
	OrgResumed       Kind = "org.resumed"
	SettingsChanged  Kind = "settings.changed"
	ServiceSuspended Kind = "service.suspended"
	ServiceResumed   Kind = "service.resumed"
	ServiceDeleted   Kind = "service.deleted"
	ServiceRestored  Kind = "service.restored"

	InstanceCrashed   Kind = "instance.crashed"
	InstanceOOM       Kind = "instance.oom"
	InstanceRestarted Kind = "instance.restarted"
	InstanceUnhealthy Kind = "instance.unhealthy"

	DiskNearlyFull Kind = "disk.nearly_full"
	DiskFull       Kind = "disk.full"
	DiskHostAway   Kind = "disk.host_unavailable"
	DiskRemoved    Kind = "disk.removed"

	ShellOpened Kind = "shell.opened"
	ShellClosed Kind = "shell.closed"

	AlertFired Kind = "alert.fired"
)

// kinds is the registry: every Kind and what it means, for the API's documentation and for
// refusing a mistyped kind at the point of writing.
var kinds = map[Kind]string{
	DeployStarted:    "A deployment was placed on a host and sent to it",
	DeploySucceeded:  "A deployment finished and is now serving",
	DeployFailed:     "A deployment failed; the previous release, if any, keeps serving",
	DeployCanceled:   "A deployment was canceled before it finished",
	DeploySkipped:    "A deployment was not needed because the release is already running",
	PlanChanged:      "The organization moved to another plan",
	OrgSuspended:     "The platform suspended the organization: its sites answer 503 and nothing in it can be changed (the reason is in the payload)",
	OrgResumed:       "The platform lifted the organization's suspension",
	SettingsChanged:  "Settings of a service environment were overridden or restored (the names, never the values)",
	ServiceSuspended: "A person stopped a service; it answers 503 until resumed",
	ServiceResumed:   "A suspended service was started again",
	ServiceDeleted:   "A service was stopped and taken out of use in this environment",
	ServiceRestored:  "A deleted service was brought back",

	InstanceCrashed:   "The service's process exited on its own (the exit code is in the payload)",
	InstanceOOM:       "The service was killed for using more memory than its limit",
	InstanceRestarted: "The service's container was started again after it stopped",
	InstanceUnhealthy: "The service's health check started failing",

	DiskNearlyFull: "The service's disk is 80% full (the payload has what it holds and its size); the limit is a warning, not a wall",
	DiskFull:       "The service's disk holds as much as its size allows; nothing stops writes, but it should be cleaned or grown",
	DiskHostAway:   "The host that holds the service's disk is not available; the disk cannot move, so the service waits for that host",
	DiskRemoved:    "A disk's data was deleted from its host (after the retention period or when a person asked)",

	ShellOpened: "A person opened a shell in an instance (who and which instance; never what was typed)",
	ShellClosed: "A shell ended (how long it was open and how it ended; never what was typed)",

	AlertFired: "An observability alert rule started firing (the rule, the value over its window and the threshold are in the payload)",
}

// Kinds returns every registered kind, sorted.
func Kinds() []Kind {
	out := make([]Kind, 0, len(kinds))
	for k := range kinds {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Known reports whether k is a registered kind.
func Known(k Kind) bool { _, ok := kinds[k]; return ok }

// Describe returns what a kind means, or "" if it is not registered.
func Describe(k Kind) string { return kinds[k] }

// Actor is who caused an event.
type Actor struct {
	Kind string    // "user", "api_key" or "system"
	ID   uuid.UUID // the user; zero for the system
}

// System is the actor for things the platform does by itself.
var System = Actor{Kind: "system"}

// Event is one entry to record.
type Event struct {
	OrgID uuid.UUID
	// ProjectID may be set on its own for project-level events. When ServiceEnvID is set the
	// project is taken from it.
	ProjectID    uuid.UUID
	ServiceEnvID uuid.UUID
	Kind         Kind
	Actor        Actor
	// Payload is shown to every member of the organization who can read events, so it must
	// hold no secret values, addresses or tokens: ids, names and short messages only.
	Payload map[string]any
}

// MaxPayloadBytes bounds one event's payload.
const MaxPayloadBytes = 4 << 10

// Errors from Record. They are programming errors, not conditions to handle at runtime.
var (
	ErrUnknownKind = errors.New("events: kind is not registered")
	ErrNoOrg       = errors.New("events: an event needs an organization")
	ErrBadActor    = errors.New("events: actor kind must be user, api_key or system")
	ErrPayloadSize = errors.New("events: payload is too large")
)

// Writer is the part of the generated queries that Record needs. *db.Queries satisfies it,
// including the transaction-scoped copy.
type Writer interface {
	InsertServiceEvent(ctx context.Context, arg db.InsertServiceEventParams) (db.ServiceEvent, error)
}

// Record writes e. Call it with the queries of the transaction that makes the change.
func Record(ctx context.Context, w Writer, e Event) (int64, error) {
	switch {
	case !Known(e.Kind):
		return 0, fmt.Errorf("%w: %q", ErrUnknownKind, e.Kind)
	case e.OrgID == uuid.Nil:
		return 0, ErrNoOrg
	case e.Actor.Kind != "user" && e.Actor.Kind != "api_key" && e.Actor.Kind != "system":
		return 0, ErrBadActor
	}
	payload := e.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("events: payload: %w", err)
	}
	if len(raw) > MaxPayloadBytes {
		return 0, fmt.Errorf("%w: %d bytes", ErrPayloadSize, len(raw))
	}
	row, err := w.InsertServiceEvent(ctx, db.InsertServiceEventParams{
		OrgID: e.OrgID, ProjectID: nullUUID(e.ProjectID), ServiceEnvID: nullUUID(e.ServiceEnvID),
		Kind: string(e.Kind), ActorKind: e.Actor.Kind, ActorID: nullUUID(e.Actor.ID), Payload: raw,
	})
	if err != nil {
		return 0, err
	}
	// The kinds webhooks share with the timeline go to the outbox in the same transaction. A Writer that cannot (a test
	// double) records the timeline alone.
	if ow, ok := w.(webhooks.Writer); ok && webhooks.FromTimeline(string(e.Kind)) {
		var pid uuid.UUID
		if row.ProjectID.Valid {
			pid = row.ProjectID.UUID
		}
		if err := webhooks.Emit(ctx, ow, webhooks.Event{
			OrgID: e.OrgID, Kind: webhooks.Kind(e.Kind), ProjectID: pid, ServiceEnvID: e.ServiceEnvID, Payload: payload,
		}); err != nil {
			return 0, err
		}
	}
	return row.ID, nil
}

func nullUUID(id uuid.UUID) uuid.NullUUID { return uuid.NullUUID{UUID: id, Valid: id != uuid.Nil} }
