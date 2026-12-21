package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/billing"
	"transform-deploy/control-plane/tests/support"
)

type billingView struct {
	Plan          string
	PlanName      string `json:"plan_name"`
	PriceCents    int    `json:"price_cents"`
	Interval      string
	RenewsAt      *string `json:"renews_at"`
	BillingEmail  string  `json:"billing_email"`
	PaymentMethod *struct {
		Brand, Last4 string
	} `json:"payment_method"`
	Catalog []struct {
		Plan, Name       string
		PriceCents       int `json:"price_cents"`
		AnnualPriceCents int `json:"annual_price_cents"`
	}
}

func (w *world) billing(t *testing.T, by *actor) billingView {
	t.Helper()
	r := by.Do("GET", "/api/v1/orgs/alpha/billing", nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var b billingView
	r.JSON(&b)
	return b
}

// With the built-in provider a paid plan starts at once, nothing is charged (the invoice is open), and cancelling goes
// back to Hobby; prices come from the plans.
func TestCheckoutPortalAndCancelWithTheBuiltInProvider(t *testing.T) {
	w := newWorld(t)
	b := w.billing(t, w.admin)
	if b.PriceCents != 0 || b.Interval != "month" || b.RenewsAt != nil || b.BillingEmail != "alice@example.test" || len(b.Catalog) != 3 ||
		b.Catalog[1].Plan != "team" || b.Catalog[1].Name != "Pro" || b.Catalog[1].PriceCents != 1200 || b.Catalog[2].AnnualPriceCents != 4083 {
		t.Fatalf("%+v", b)
	}
	if r := w.dev.Do("GET", "/api/v1/orgs/alpha/billing", nil); r.Status != 403 {
		t.Fatalf("a developer read billing: %d", r.Status)
	}
	if r := w.admin.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "team", "interval": "month"}); r.Status != 403 {
		t.Fatalf("an admin started a checkout: %d", r.Status)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "hobby", "interval": "month"}); r.Status != 422 || !strings.Contains(r.Body, "Choose a paid plan.") {
		t.Fatalf("free plan: %d %s", r.Status, r.Body)
	}
	r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "team", "interval": "month"})
	if r.Status != 200 || !strings.Contains(r.Body, `"url":"/alpha/settings/billing?checkout=success"`) {
		t.Fatalf("checkout: %d %s", r.Status, r.Body)
	}
	b = w.billing(t, w.owner)
	if b.PlanName != "Pro" || b.PriceCents != 1200 || b.RenewsAt == nil || b.PaymentMethod != nil {
		t.Fatalf("after checkout: %+v", b)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "team", "interval": "month"}); r.Status != 409 || !strings.Contains(r.Body, "already on Pro") {
		t.Fatalf("again: %d %s", r.Status, r.Body)
	}
	// Paying yearly is the same plan at the annual price, invoiced for twelve months.
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "team", "interval": "year"}); r.Status != 200 {
		t.Fatalf("yearly: %d %s", r.Status, r.Body)
	}
	if b := w.billing(t, w.owner); b.Interval != "year" || b.PriceCents != 1000 {
		t.Fatalf("yearly: %+v", b)
	}
	var inv struct {
		Items []struct {
			ID, Number, Status string
			AmountCents        int    `json:"amount_cents"`
			PdfURL             string `json:"pdf_url"`
		}
	}
	r = w.admin.Do("GET", "/api/v1/orgs/alpha/invoices", nil)
	r.JSON(&inv)
	if len(inv.Items) != 2 || inv.Items[0].AmountCents != 12000 || inv.Items[1].AmountCents != 1200 || inv.Items[0].Status != "open" ||
		!strings.HasPrefix(inv.Items[0].Number, "TRF-") || inv.Items[0].PdfURL != "/api/v1/orgs/alpha/invoices/"+inv.Items[0].ID+"/pdf" {
		t.Fatalf("%s", r.Body)
	}
	pdf := w.admin.Do("GET", inv.Items[0].PdfURL, nil)
	if pdf.Status != 200 || !strings.HasPrefix(pdf.Body, "%PDF-1.4") || !strings.Contains(pdf.Body, inv.Items[0].Number) || pdf.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("pdf: %d %q", pdf.Status, pdf.Header.Get("Content-Type"))
	}
	if r := w.otherOwner.Do("GET", strings.Replace(inv.Items[0].PdfURL, "/alpha/", "/bravo/", 1), nil); r.Status != 404 {
		t.Fatalf("another team's invoice: %d", r.Status)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/portal", nil); r.Status != 200 || !strings.Contains(r.Body, `"url":"/alpha/settings/billing?portal=1"`) {
		t.Fatalf("portal: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("PATCH", "/api/v1/orgs/alpha/billing", map[string]string{"billing_email": "money@alpha.example"}); r.Status != 200 || !strings.Contains(r.Body, "money@alpha.example") {
		t.Fatalf("email: %d %s", r.Status, r.Body)
	}
	r = w.owner.Do("POST", "/api/v1/orgs/alpha/billing/cancel", nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"plan":"hobby"`) || !strings.Contains(r.Body, `"renews_at":null`) {
		t.Fatalf("cancel: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/cancel", nil); r.Status != 409 || !strings.Contains(r.Body, "This team is on Hobby.") {
		t.Fatalf("cancel again: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from service_events where kind = 'org.plan_changed'`); n != 2 {
		t.Fatalf("%d plan changes on the timeline", n)
	}
}

// Spend is priced usage beyond the plan. Hobby has none to limit; on a paid plan a limit sends the chosen alerts and,
// when asked, pauses the team's sites until it is raised.
func TestSpendLimitsAlertAndPause(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BILLING_RATES", `{"requests_per_million_cents": 100000}`)) // 1 cent per 10 requests
	put := func(by *actor, body map[string]any) *support.Reply {
		return by.Do("PUT", "/api/v1/orgs/alpha/billing/spend", body)
	}
	if r := put(w.owner, map[string]any{"limit_cents": 500, "alerts": []int{50}, "pause_at_limit": false}); r.Status != 402 || !strings.Contains(r.Body, "Hobby has no paid usage") {
		t.Fatalf("hobby: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	if r := put(w.owner, map[string]any{"limit_cents": nil, "alerts": []int{}, "pause_at_limit": true}); r.Status != 422 || !strings.Contains(r.Body, "Set a limit first") {
		t.Fatalf("pause without limit: %d %s", r.Status, r.Body)
	}
	r := put(w.owner, map[string]any{"limit_cents": 500, "alerts": []int{100, 50, 50}, "pause_at_limit": true})
	if r.Status != 200 || !strings.Contains(r.Body, `"alerts":[50,100]`) || !strings.Contains(r.Body, `"spent_cents":0`) {
		t.Fatalf("set: %d %s", r.Status, r.Body)
	}
	// 6,000 requests served: 600 cents, past the limit.
	ctx := context.Background()
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	var org uuid.UUID
	_ = w.app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = 'alpha'`).Scan(&org)
	if _, err := w.app.Store.Pool.Exec(ctx, `insert into request_metrics (service_env_id, org_id, res, ts, c2xx, lat) values ($1, $2, 0, now(), 6000, array_fill(0::bigint, array[11]))`, se, org); err != nil {
		t.Fatal(err)
	}
	if err := w.app.App.Background.RunOnce(ctx, "billing-spend"); err != nil {
		t.Fatal(err)
	}
	if r := w.admin.Do("GET", "/api/v1/orgs/alpha/billing/spend", nil); !strings.Contains(r.Body, `"spent_cents":600`) {
		t.Fatalf("spent: %s", r.Body)
	}
	if n := w.count(`select count(*) from billing_accounts where paused_at is not null`); n != 1 {
		t.Fatal("not paused at the limit")
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'usage.threshold' and payload->>'what' = 'spend' and payload->>'percent' = '100'`); n != 1 {
		t.Fatalf("%d spend alerts", n)
	}
	if n := w.count(`select count(*) from mail_outbox where kind = 'usage_80'`); n < 1 {
		t.Fatal("no mail to the owner")
	}
	// The same alert is not sent twice in a period.
	_ = w.app.App.Background.RunOnce(ctx, "billing-spend")
	if n := w.count(`select count(*) from webhook_outbox where kind = 'usage.threshold'`); n != 1 {
		t.Fatalf("%d alerts after a second check", n)
	}
	// The team can still change its billing while paused; raising the limit lifts the pause at once.
	if r := put(w.owner, map[string]any{"limit_cents": 1000, "alerts": []int{50, 100}, "pause_at_limit": true}); r.Status != 200 {
		t.Fatalf("raise: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from billing_accounts where paused_at is not null`); n != 0 {
		t.Fatal("still paused after the limit was raised")
	}
}

// An external provider's checkout completes through its signed webhook: the plan changes, the invoice is paid and the
// card is shown. An unsigned or wrongly signed call changes nothing.
func TestAnExternalProviderCompletesCheckoutThroughItsWebhook(t *testing.T) {
	secret := "a-webhook-secret-of-some-length"
	w := newWorldWith(t, support.WithEnv("CP_BILLING_PROVIDER", "external"),
		support.WithEnv("CP_BILLING_CHECKOUT_URL", "https://pay.example/checkout?team={org}&plan={plan}&every={interval}&back={return}"),
		support.WithEnv("CP_BILLING_WEBHOOK_SECRET", secret))
	r := w.owner.Do("POST", "/api/v1/orgs/alpha/billing/checkout", map[string]string{"plan": "scale", "interval": "year"})
	if r.Status != 200 || !strings.Contains(r.Body, "https://pay.example/checkout?team=alpha\\u0026plan=scale\\u0026every=year\\u0026back=http") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if b := w.billing(t, w.owner); b.Plan != "hobby" {
		t.Fatalf("the plan changed before the provider said so: %+v", b)
	}
	send := func(body, sig string) *support.Reply {
		h := []string{"Content-Type", "application/json"}
		if sig != "" {
			h = append(h, "X-Transform-Billing-Signature", sig)
		}
		return w.app.Anonymous("POST", "/webhooks/billing", json.RawMessage(body), h...)
	}
	ev := `{"type":"checkout.completed","org":"alpha","plan":"scale","interval":"year","card":{"brand":"Visa","last4":"4242","exp_month":12,"exp_year":2029}}`
	if r := send(ev, ""); r.Status != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", r.Status)
	}
	if r := send(ev, billing.Sign([]byte("wrong-secret-entirely"), []byte(ev))); r.Status != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", r.Status)
	}
	if r := send(ev, billing.Sign([]byte(secret), []byte(ev))); r.Status != 204 {
		t.Fatalf("signed: %d %s", r.Status, r.Body)
	}
	b := w.billing(t, w.owner)
	if b.Plan != "scale" || b.Interval != "year" || b.PaymentMethod == nil || b.PaymentMethod.Last4 != "4242" {
		t.Fatalf("after the webhook: %+v", b)
	}
	if n := w.count(`select count(*) from invoices where status = 'paid' and amount_cents = 4083 * 12`); n != 1 {
		t.Fatal("no paid invoice")
	}
	cancel := `{"type":"subscription.canceled","org":"alpha"}`
	if r := send(cancel, billing.Sign([]byte(secret), []byte(cancel))); r.Status != 204 {
		t.Fatalf("cancel: %d %s", r.Status, r.Body)
	}
	if b := w.billing(t, w.owner); b.Plan != "hobby" {
		t.Fatalf("after cancel: %+v", b)
	}
}

// When what a team uses reaches 80% of what its plan allows, its owners and admins hear about it once a day.
func TestTeamsHearWhenTheyNearAPlanLimit(t *testing.T) {
	w := newWorld(t)
	support.SeedServiceEnv(t, w.app, w.alphaProject, "web", "production")
	support.SeedServiceEnv(t, w.app, w.alphaProject, "worker", "production")
	ctx := context.Background()
	// Hobby allows 3 services; alpha has three now.
	if err := w.app.App.Background.RunOnce(ctx, "usage-threshold"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'usage.threshold' and payload->>'what' = 'services'`); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	if n := w.count(`select count(*) from mail_outbox where kind = 'usage_80'`); n != 2 { // the owner and the admin
		t.Fatalf("%d mails", n)
	}
	if err := w.app.App.Background.RunOnce(ctx, "usage-threshold"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'usage.threshold'`); n != 1 {
		t.Fatalf("warned twice in a day: %d", n)
	}
}
