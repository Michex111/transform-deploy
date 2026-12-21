package webhooks_test

import (
	"testing"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/webhooks"
)

// The kinds a webhook can subscribe to are the API's WebhookEventKind, in its order, and no others.
func TestEveryKindIsInTheAPIAndTheOtherWayRound(t *testing.T) {
	sw, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	enum := sw.Components.Schemas["WebhookEventKind"].Value.Enum
	if len(enum) != len(webhooks.Kinds) {
		t.Fatalf("the API has %d kinds, Go has %d", len(enum), len(webhooks.Kinds))
	}
	for i, v := range enum {
		if string(webhooks.Kinds[i]) != v.(string) {
			t.Errorf("position %d: API %v, Go %s", i, v, webhooks.Kinds[i])
		}
	}
}

// A kind copied from the timeline must be a timeline kind, or nothing would ever copy it.
func TestKindsSharedWithTheTimelineAreTimelineKinds(t *testing.T) {
	n := 0
	for _, k := range webhooks.Kinds {
		if webhooks.FromTimeline(string(k)) {
			n++
			if !events.Known(events.Kind(k)) {
				t.Errorf("%s is copied from the timeline but is not a timeline kind", k)
			}
		}
	}
	if n != 5 {
		t.Errorf("%d kinds are shared with the timeline, want 5", n)
	}
	if webhooks.FromTimeline("settings.changed") {
		t.Error("a timeline kind that is not a webhook kind was copied")
	}
}
