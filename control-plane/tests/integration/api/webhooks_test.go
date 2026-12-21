package api_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/webhooks"
	"transform-deploy/control-plane/tests/support"
)

// receiver is a TLS endpoint that records what it is sent and answers with status.
type receiver struct {
	srv    *httptest.Server
	caFile string
	mu     sync.Mutex
	got    []received
	status int
}

type received struct {
	Header http.Header
	Body   []byte
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{status: 200}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.got = append(r.got, received{Header: req.Header.Clone(), Body: b})
		st := r.status
		r.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(r.srv.Close)
	r.caFile = filepath.Join(t.TempDir(), "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.srv.Certificate().Raw})
	if err := os.WriteFile(r.caFile, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *receiver) setStatus(s int) { r.mu.Lock(); r.status = s; r.mu.Unlock() }

func (r *receiver) all() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]received(nil), r.got...)
}

func (r *receiver) envelopes(t *testing.T) []webhooks.Envelope {
	t.Helper()
	var out []webhooks.Envelope
	for _, g := range r.all() {
		var e webhooks.Envelope
		if err := json.Unmarshal(g.Body, &e); err != nil {
			t.Fatalf("%v: %s", err, g.Body)
		}
		out = append(out, e)
	}
	return out
}

func newWebhookWorld(t *testing.T) (*world, *receiver) {
	t.Helper()
	rec := newReceiver(t)
	w := newWorldWith(t, support.WithEnv("CP_WEBHOOK_ALLOW_PRIVATE", "true"), support.WithEnv("CP_WEBHOOK_CA_FILE", rec.caFile))
	return w, rec
}

type hookCreated struct {
	Webhook struct {
		ID           string
		URL          string
		Events       []string
		Enabled      bool
		SecretHint   string          `json:"secret_hint"`
		LastDelivery json.RawMessage `json:"last_delivery"`
	}
	Secret string
}

func (w *world) runWebhooks(t *testing.T) {
	t.Helper()
	if err := w.app.App.Background.RunOnce(context.Background(), "webhook-dispatch"); err != nil {
		t.Fatal(err)
	}
}

func (w *world) orgID(t *testing.T, slug string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := w.app.Store.Pool.QueryRow(context.Background(), `select id from orgs where slug = $1`, slug).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// An admin registers an https address and the events it wants; the secret is shown once and signs every delivery, a
// test ping is sent at once, and events reach the webhooks that listen to them through the outbox.
func TestWebhooksAreRegisteredSignedAndDelivered(t *testing.T) {
	w, rec := newWebhookWorld(t)
	base := "/api/v1/orgs/alpha/webhooks"
	if r := w.dev.Do("GET", base, nil); r.Status != 403 {
		t.Fatalf("a developer listed webhooks: %d", r.Status)
	}
	if r := w.admin.Do("POST", base, map[string]any{"url": "http://example.com/hook", "events": []string{"deploy.failed"}}); r.Status != 422 || !strings.Contains(r.Body, "Use an https URL") {
		t.Fatalf("http: %d %s", r.Status, r.Body)
	}
	if r := w.admin.Do("POST", base, map[string]any{"url": rec.srv.URL + "/hook", "events": []string{}}); r.Status/100 != 4 {
		t.Fatalf("no events: %d %s", r.Status, r.Body)
	}
	r := w.admin.Do("POST", base, map[string]any{"url": rec.srv.URL + "/hook?token=abc", "events": []string{"deploy.failed", "member.added", "deploy.failed"}})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	var c hookCreated
	r.JSON(&c)
	if !strings.HasPrefix(c.Secret, "whsec_") || len(c.Secret) != 38 || c.Webhook.SecretHint != c.Secret[34:] ||
		strings.Join(c.Webhook.Events, ",") != "deploy.failed,member.added" || !c.Webhook.Enabled {
		t.Fatalf("%s", r.Body)
	}
	list := w.admin.Do("GET", base, nil)
	if list.Status != 200 || strings.Contains(list.Body, c.Secret) || !strings.Contains(list.Body, c.Webhook.ID) || strings.Contains(list.Body, "last_delivery") {
		t.Fatalf("list: %s", list.Body)
	}
	if n := w.count(`select count(*) from audit_log where action = 'webhook.created' and metadata::text not like '%whsec_%' and metadata::text not like '%token=abc%'`); n != 1 {
		t.Fatalf("%d audit rows without the secret or the address's token", n)
	}

	// The test ping goes out now and is the first delivery.
	r = w.admin.Do("POST", base+"/"+c.Webhook.ID+"/test", nil)
	if r.Status != 201 || !strings.Contains(r.Body, `"event":"ping"`) || !strings.Contains(r.Body, `"status":200`) || !strings.Contains(r.Body, `"ok":true`) {
		t.Fatalf("ping: %d %s", r.Status, r.Body)
	}
	got := rec.all()
	if len(got) != 1 || got[0].Header.Get(webhooks.EventHeader) != "ping" || got[0].Header.Get("Content-Type") != "application/json" ||
		!webhooks.Verify(c.Secret, got[0].Body, got[0].Header.Get(webhooks.SignatureHeader)) {
		t.Fatalf("the ping was not signed with the secret: %+v", got)
	}

	// Adding a member emits member.added; a deploy.started (not subscribed) reaches nobody.
	addMember(t, w.owner, "alpha", w.spare[0], "viewer")
	org := w.orgID(t, "alpha")
	ctx := context.Background()
	if _, err := w.app.Store.Pool.Exec(ctx, `insert into webhook_outbox (org_id, kind, payload) values ($1, 'deploy.started', '{}')`, org); err != nil {
		t.Fatal(err)
	}
	w.runWebhooks(t)
	envs := rec.envelopes(t)
	if len(envs) != 2 || envs[1].Type != "member.added" || envs[1].Org.Slug != "alpha" || envs[1].ID != rec.all()[1].Header.Get(webhooks.DeliveryHeader) {
		t.Fatalf("%+v", envs)
	}
	if n := w.count(`select count(*) from webhook_outbox where dispatched_at is null`); n != 0 {
		t.Fatalf("%d events left undispatched", n)
	}
	r = w.admin.Do("GET", base+"/"+c.Webhook.ID+"/deliveries", nil)
	var dl struct{ Items []struct{ Event string } }
	r.JSON(&dl)
	if len(dl.Items) != 2 || dl.Items[0].Event != "member.added" || dl.Items[1].Event != "ping" {
		t.Fatalf("deliveries: %s", r.Body)
	}
	if list := w.admin.Do("GET", base, nil); !strings.Contains(list.Body, `"last_delivery":{`) || !strings.Contains(list.Body, `"event":"member.added"`) {
		t.Fatalf("last delivery: %s", list.Body)
	}

	// A failed deployment is delivered with its service, and mailed to every member who wants that mail.
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	prefs := map[string]any{"prefs": map[string]any{
		"deploy_failed": map[string]bool{"in_app": true, "email": false}, "alert_fired": map[string]bool{"in_app": true, "email": true},
		"usage_80": map[string]bool{"in_app": true, "email": true}, "invite": map[string]bool{"in_app": true, "email": false},
	}}
	if r := w.viewer.Do("PUT", "/api/v1/me/notification-prefs", prefs); r.Status != 200 {
		t.Fatalf("prefs: %d %s", r.Status, r.Body)
	}
	if _, err := w.app.Store.Pool.Exec(ctx, `insert into webhook_outbox (org_id, kind, service_env_id, payload) values ($1, 'deploy.failed', $2, '{"deployment_id":"d-1","message":"exit status 1"}')`, org, se); err != nil {
		t.Fatal(err)
	}
	w.runWebhooks(t)
	envs = rec.envelopes(t)
	if len(envs) != 3 || envs[2].Type != "deploy.failed" || envs[2].Data["service_env_id"] != se.String() || envs[2].Data["message"] != "exit status 1" {
		t.Fatalf("%+v", envs)
	}
	// alice, adam, dana and spare0 get it; victor turned it off.
	if n := w.count(`select count(*) from mail_outbox where kind = 'deploy_failed' and subject like 'Deployment failed: %' and body like '%exit status 1%'`); n != 4 {
		t.Fatalf("%d deploy_failed mails", n)
	}
	if n := w.count(`select count(*) from mail_outbox where kind = 'deploy_failed' and to_addr = $1`, w.viewer.Email); n != 0 {
		t.Fatal("mailed someone who turned that mail off")
	}

	// Turned off, a webhook gets nothing; its events can change.
	if r := w.admin.Do("PATCH", base+"/"+c.Webhook.ID, map[string]any{}); r.Status/100 != 4 {
		t.Fatalf("empty patch: %d", r.Status)
	}
	r = w.admin.Do("PATCH", base+"/"+c.Webhook.ID, map[string]any{"enabled": false, "events": []string{"member.removed"}})
	if r.Status != 200 || !strings.Contains(r.Body, `"enabled":false`) || !strings.Contains(r.Body, `"events":["member.removed"]`) || !strings.Contains(r.Body, `"last_delivery"`) {
		t.Fatalf("patch: %d %s", r.Status, r.Body)
	}
	if _, err := w.app.Store.Pool.Exec(ctx, `insert into webhook_outbox (org_id, kind, payload) values ($1, 'member.removed', '{}')`, org); err != nil {
		t.Fatal(err)
	}
	w.runWebhooks(t)
	if len(rec.all()) != 3 {
		t.Fatal("a turned-off webhook was sent an event")
	}

	// Ten per organization.
	for i := 1; i < 10; i++ {
		if r := w.admin.Do("POST", base, map[string]any{"url": "https://hooks.example/" + uuid.NewString(), "events": []string{"alert.fired"}}); r.Status != 201 {
			t.Fatalf("hook %d: %d %s", i, r.Status, r.Body)
		}
	}
	if r := w.admin.Do("POST", base, map[string]any{"url": "https://hooks.example/eleven", "events": []string{"alert.fired"}}); r.Status != 409 || !strings.Contains(r.Body, "An organization may have 10 webhooks.") {
		t.Fatalf("eleventh: %d %s", r.Status, r.Body)
	}

	// Ids of another team, malformed ids and deleted webhooks are all not found.
	for _, path := range []string{"/api/v1/orgs/bravo/webhooks/" + c.Webhook.ID + "/deliveries", base + "/not-a-uuid/deliveries", base + "/" + uuid.NewString() + "/test"} {
		by := w.admin
		if strings.Contains(path, "/bravo/") {
			by = w.otherOwner
		}
		if r := by.Do(map[bool]string{true: "POST", false: "GET"}[strings.HasSuffix(path, "/test")], path, nil); r.Status != 404 {
			t.Fatalf("%s: %d", path, r.Status)
		}
	}
	if r := w.admin.Do("DELETE", base+"/"+c.Webhook.ID, nil); r.Status != 204 {
		t.Fatalf("delete: %d", r.Status)
	}
	if r := w.admin.Do("GET", base+"/"+c.Webhook.ID+"/deliveries", nil); r.Status != 404 {
		t.Fatalf("after delete: %d", r.Status)
	}
	if n := w.count(`select count(*) from webhook_deliveries where webhook_id = $1`, uuid.MustParse(c.Webhook.ID)); n != 0 {
		t.Fatal("deliveries outlived their webhook")
	}
}

// A delivery the endpoint refuses is tried again with backoff, five times in all, and then given up; a test ping is
// never retried.
func TestWebhookDeliveriesAreRetriedThenGivenUp(t *testing.T) {
	w, rec := newWebhookWorld(t)
	rec.setStatus(503)
	r := w.admin.Do("POST", "/api/v1/orgs/alpha/webhooks", map[string]any{"url": rec.srv.URL, "events": []string{"member.added"}})
	var c hookCreated
	r.JSON(&c)
	if r := w.admin.Do("POST", "/api/v1/orgs/alpha/webhooks/"+c.Webhook.ID+"/test", nil); r.Status != 201 || !strings.Contains(r.Body, `"status":503`) || !strings.Contains(r.Body, `"ok":false`) {
		t.Fatalf("ping: %d %s", r.Status, r.Body)
	}
	addMember(t, w.owner, "alpha", w.spare[0], "viewer")
	w.runWebhooks(t)
	due := `select count(*) from webhook_deliveries where event = 'member.added' and next_attempt_at > now() + interval '50 seconds'`
	if n := w.count(due); n != 1 {
		t.Fatal("a failed delivery was not scheduled again")
	}
	ctx := context.Background()
	for i := 2; i <= 5; i++ {
		if _, err := w.app.Store.Pool.Exec(ctx, `update webhook_deliveries set next_attempt_at = now() where next_attempt_at is not null`); err != nil {
			t.Fatal(err)
		}
		w.runWebhooks(t)
	}
	if n := w.count(`select count(*) from webhook_deliveries where event = 'member.added' and attempts = 5 and next_attempt_at is null and status = 503 and not ok`); n != 1 {
		t.Fatal("not given up after five attempts")
	}
	if n := w.count(`select count(*) from webhook_deliveries where event = 'ping' and attempts = 1 and next_attempt_at is null`); n != 1 {
		t.Fatal("the ping was retried")
	}
	if got := len(rec.all()); got != 6 {
		t.Fatalf("%d requests, want 6", got)
	}

	// Once the endpoint answers, the next attempt succeeds.
	rec.setStatus(204)
	addMember(t, w.owner, "alpha", w.spare[1], "viewer")
	w.runWebhooks(t)
	if n := w.count(`select count(*) from webhook_deliveries where ok and status = 204 and next_attempt_at is null`); n != 1 {
		t.Fatal("not delivered")
	}
}

// Without CP_WEBHOOK_ALLOW_PRIVATE the platform refuses addresses on its own networks when they are registered, and at
// dial time when a name resolves to one.
func TestWebhooksCannotReachPrivateAddresses(t *testing.T) {
	rec := newReceiver(t)
	w := newWorldWith(t, support.WithEnv("CP_WEBHOOK_CA_FILE", rec.caFile))
	for _, u := range []string{"https://127.0.0.1/hook", "https://[::1]:8443/x", "https://localhost/x", "https://169.254.169.254/latest", "https://10.1.2.3/"} {
		if r := w.admin.Do("POST", "/api/v1/orgs/alpha/webhooks", map[string]any{"url": u, "events": []string{"deploy.failed"}}); r.Status != 422 || !strings.Contains(r.Body, "private network") {
			t.Fatalf("%s: %d %s", u, r.Status, r.Body)
		}
	}
	// A name (not an address literal) passes registration; one that resolves to loopback is refused when dialed.
	r := w.admin.Do("POST", "/api/v1/orgs/alpha/webhooks", map[string]any{"url": "https://hooks.example/", "events": []string{"deploy.failed"}})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var c hookCreated
	r.JSON(&c)
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update webhooks set url = $1 where id = $2`, strings.Replace(rec.srv.URL, "127.0.0.1", "localhost", 1), uuid.MustParse(c.Webhook.ID)); err != nil {
		t.Fatal(err)
	}
	r = w.admin.Do("POST", "/api/v1/orgs/alpha/webhooks/"+c.Webhook.ID+"/test", nil)
	if r.Status != 201 || !strings.Contains(r.Body, `"status":null`) || !strings.Contains(r.Body, `"ok":false`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if len(rec.all()) != 0 {
		t.Fatal("the request reached a loopback address")
	}
	if n := w.count(`select count(*) from webhook_deliveries where last_error like 'refused:%'`); n != 1 {
		t.Fatal("the refusal is not recorded")
	}
}
