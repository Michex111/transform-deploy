package deploy_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

type timelineRow struct {
	Kind, ActorKind string
	Payload         map[string]any
	HasEnv          bool
}

// timeline reads the organization's events oldest first, straight from the table.
func (w *world) timeline() []timelineRow {
	w.t.Helper()
	rows, err := w.app.Store.Pool.Query(context.Background(),
		`select kind, actor_kind, payload, service_env_id is not null from service_events where org_id = $1 order by id`, w.org.ID)
	must(w.t, err)
	defer rows.Close()
	var out []timelineRow
	for rows.Next() {
		var r timelineRow
		var raw []byte
		must(w.t, rows.Scan(&r.Kind, &r.ActorKind, &raw, &r.HasEnv))
		must(w.t, json.Unmarshal(raw, &r.Payload))
		out = append(out, r)
	}
	must(w.t, rows.Err())
	return out
}

func kindsOf(rows []timelineRow) []string {
	var k []string
	for _, r := range rows {
		k = append(k, r.Kind)
	}
	return k
}

func TestTheTimelineFollowsADeploymentToSuccess(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()

	got := kindsOf(w.timeline())
	if strings.Join(got, ",") != "deploy.started,deploy.succeeded" {
		t.Fatalf("the api service's deployment left %v", got)
	}
	for _, r := range w.timeline() {
		if r.ActorKind != "system" || !r.HasEnv {
			t.Errorf("%+v", r)
		}
		for _, key := range []string{"deployment_id", "build_id", "trigger"} {
			if r.Payload[key] == nil || r.Payload[key] == "" {
				t.Errorf("%s: no %s in %v", r.Kind, key, r.Payload)
			}
		}
	}
	// What the event says must be the same deployment the API reports.
	d := w.lastDeployment("api")
	if w.timeline()[1].Payload["deployment_id"] != d.ID.String() {
		t.Errorf("event names %v, deployment is %s", w.timeline()[1].Payload["deployment_id"], d.ID)
	}
}

func TestTheTimelineRecordsFailuresWithoutLeakingSecrets(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	// The agent's message quotes the secret value, as a crashing app's log tail could.
	h.fail(h.next(), pb.ErrorCode_HEALTH_CHECK_FAILED, "health check failed: connecting to postgres://app:s3cr3t-pw@db.internal/app", "")
	w.waitStatus(w.lastDeployment("api").ID, "failed")
	w.settled()

	rows := w.timeline()
	if got := strings.Join(kindsOf(rows), ","); got != "deploy.started,deploy.failed" {
		t.Fatalf("%s", got)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "s3cr3t-pw") {
		t.Fatalf("a secret value reached the timeline: %s", raw)
	}
	if msg, _ := rows[1].Payload["message"].(string); msg == "" {
		t.Error("the failure has no message")
	}
}

func TestCancelingAWaitingDeploymentIsAttributedToThePerson(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.accept(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "in_progress")
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	w.waitCount("api", 2)
	waiting := w.lastDeployment("api")
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/deployments/"+waiting.ID.String()+"/cancel", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	var actor string
	var who string
	w.q(`select actor_kind, actor_id::text from service_events where org_id = $1 and kind = 'deploy.canceled'`, w.org.ID).scan(&actor, &who)
	if actor != "user" || who != w.dev.ID.String() {
		t.Fatalf("canceled by %s %s, want the developer %s", actor, who, w.dev.ID)
	}
}
