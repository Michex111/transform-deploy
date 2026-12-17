package deploy

import (
	"context"
	"unicode/utf8"

	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store/db"
)

// eventMessageMax bounds the message copied into a timeline event.
const eventMessageMax = 500

// lifecycleKind maps a deployment status to the timeline event it produces. Statuses that
// are not news to a person watching (pending, superseded) produce none.
func lifecycleKind(status string) (events.Kind, bool) {
	switch status {
	case "succeeded":
		return events.DeploySucceeded, true
	case "failed":
		return events.DeployFailed, true
	case "canceled":
		return events.DeployCanceled, true
	case "skipped":
		return events.DeploySkipped, true
	}
	return "", false
}

// recordLifecycle writes the deployment's timeline event for a new status, using the
// transaction that changes the status. The message has already been redacted of secret values
// (it is the same text the deployment's own event log keeps).
func recordLifecycle(ctx context.Context, q events.Writer, dep db.Deployment, kind events.Kind, msg string) error {
	_, err := events.Record(ctx, q, events.Event{
		OrgID: dep.OrgID, ServiceEnvID: dep.ServiceEnvID, Kind: kind, Actor: events.System,
		Payload: map[string]any{
			"deployment_id": dep.ID.String(), "build_id": dep.BuildID.String(), "trigger": dep.Trigger,
			"message": clipMessage(msg),
		},
	})
	return err
}

// recordStatus is recordLifecycle for a final status; statuses with no event are a no-op.
func recordStatus(ctx context.Context, q events.Writer, dep db.Deployment, status, msg string) error {
	kind, ok := lifecycleKind(status)
	if !ok {
		return nil
	}
	return recordLifecycle(ctx, q, dep, kind, msg)
}

func clipMessage(s string) string {
	if len(s) <= eventMessageMax {
		return s
	}
	cut := eventMessageMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
