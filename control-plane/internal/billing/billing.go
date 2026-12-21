// Package billing is how a team pays for its plan: the seam a payment provider plugs into, the rates that price usage
// beyond the plan, and the invoice document.
//
// Two providers are built in. Manual (the default) applies a change at once and takes no payment: the platform's
// operator bills by other means, and the dashboard's checkout, portal and invoices still work, with invoices issued for
// what the plan costs. External sends a person to a hosted checkout and portal whose addresses come from configuration,
// and learns that a checkout completed from a signed webhook (POST /webhooks/billing), so no card data ever reaches the
// control plane or the dashboard.
package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// Provider moves an organization between plans on behalf of some payment system.
type Provider interface {
	// ChangePlan applies a plan change that has already been authorized. A paying provider would charge or schedule it
	// here and return an error to refuse.
	ChangePlan(ctx context.Context, org uuid.UUID, from, to string) error
	// Checkout starts paying for a plan. When the result is Completed the change is done and the API applies it now;
	// otherwise URL is the hosted checkout the browser goes to, and the provider's webhook completes it later.
	Checkout(ctx context.Context, c Checkout) (CheckoutResult, error)
	// Portal is where the browser goes to change the card and see the provider's own invoices.
	Portal(ctx context.Context, org Org, returnURL string) (string, error)
	// Cancel stops the subscription; the team goes back to the free plan at once.
	Cancel(ctx context.Context, org Org) error
	// Name is what billing_accounts.provider records.
	Name() string
}

// Org is the team a billing call is about.
type Org struct {
	ID    uuid.UUID
	Slug  string
	Email string
}

// Checkout is a request to pay for a plan.
type Checkout struct {
	Org      Org
	Plan     string
	Interval string // month or year
	// ReturnURL is where the browser comes back to (the dashboard's billing page with ?checkout=success).
	ReturnURL string
}

// CheckoutResult is where the browser goes next.
type CheckoutResult struct {
	URL       string
	Completed bool
}

// Manual is the provider for a platform that bills outside it: every change is allowed and done at once.
type Manual struct{}

// Name implements Provider.
func (Manual) Name() string { return "manual" }

// ChangePlan implements Provider.
func (Manual) ChangePlan(context.Context, uuid.UUID, string, string) error { return nil }

// Checkout implements Provider: done at once, back to the dashboard.
func (Manual) Checkout(_ context.Context, c Checkout) (CheckoutResult, error) {
	return CheckoutResult{URL: c.ReturnURL, Completed: true}, nil
}

// Portal implements Provider: there is no portal, so the dashboard's billing page is it.
func (Manual) Portal(_ context.Context, _ Org, returnURL string) (string, error) {
	return returnURL, nil
}

// Cancel implements Provider.
func (Manual) Cancel(context.Context, Org) error { return nil }

// External is a hosted checkout and portal. CheckoutURL and PortalURL are templates in which {org}, {plan}, {interval},
// {email} and {return} are replaced (query-escaped).
type External struct {
	CheckoutURL string
	PortalURL   string
}

// Name implements Provider.
func (External) Name() string { return "external" }

// ChangePlan implements Provider: the provider's webhook is what authorizes a change, so this only lets it through.
func (External) ChangePlan(context.Context, uuid.UUID, string, string) error { return nil }

func fill(tmpl string, vals map[string]string) string {
	for k, v := range vals {
		tmpl = strings.ReplaceAll(tmpl, "{"+k+"}", url.QueryEscape(v))
	}
	return tmpl
}

// Checkout implements Provider.
func (e External) Checkout(_ context.Context, c Checkout) (CheckoutResult, error) {
	if e.CheckoutURL == "" {
		return CheckoutResult{}, errors.New("billing: no checkout address is configured")
	}
	return CheckoutResult{URL: fill(e.CheckoutURL, map[string]string{
		"org": c.Org.Slug, "plan": c.Plan, "interval": c.Interval, "email": c.Org.Email, "return": c.ReturnURL,
	})}, nil
}

// Portal implements Provider.
func (e External) Portal(_ context.Context, o Org, returnURL string) (string, error) {
	if e.PortalURL == "" {
		return returnURL, nil
	}
	return fill(e.PortalURL, map[string]string{"org": o.Slug, "email": o.Email, "return": returnURL}), nil
}

// Cancel implements Provider: the provider stops charging when its own webhook says the subscription ended; the
// control plane moves the team now.
func (External) Cancel(context.Context, Org) error { return nil }

// Sign is the signature of a webhook body under secret: hex HMAC-SHA256, sent as `X-Transform-Billing-Signature:
// sha256=<hex>`.
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Verify checks a webhook's signature in constant time.
func Verify(secret, body []byte, header string) bool {
	if len(secret) == 0 {
		return false
	}
	return hmac.Equal([]byte(header), []byte(Sign(secret, body)))
}

// Event is what an external provider's webhook says happened.
type Event struct {
	Type     string `json:"type"` // checkout.completed, subscription.canceled, card.updated
	Org      string `json:"org"`  // the team's slug, as passed in the checkout address
	Plan     string `json:"plan,omitempty"`
	Interval string `json:"interval,omitempty"`
	Customer string `json:"customer,omitempty"`
	Card     *Card  `json:"card,omitempty"`
}

// Card is a card on file as the provider describes it.
type Card struct {
	Brand    string `json:"brand"`
	Last4    string `json:"last4"`
	ExpMonth int    `json:"exp_month"`
	ExpYear  int    `json:"exp_year"`
}

// Rates price usage beyond the plan, in cents. Zero rates (the default) mean nothing beyond the plan is charged, so
// spend stays at zero and a spend limit never pauses anything.
type Rates struct {
	PerMillionRequests float64 `json:"requests_per_million_cents"`
	PerGBOut           float64 `json:"egress_gb_cents"`
	PerBuildMinute     float64 `json:"build_minute_cents"`
}

// Usage is what a team used in a period.
type Usage struct {
	Requests     int64
	BytesOut     int64
	BuildMinutes float64
}

// Spent is what usage costs at these rates, in whole cents (rounded down).
func (r Rates) Spent(u Usage) int64 {
	c := float64(u.Requests)/1e6*r.PerMillionRequests + float64(u.BytesOut)/1e9*r.PerGBOut + u.BuildMinutes*r.PerBuildMinute
	if c < 0 {
		return 0
	}
	return int64(c)
}
