package config

import (
	"encoding/json"
	"errors"
	"strings"

	"transform-deploy/control-plane/internal/billing"
)

// Billing is how teams pay for plans (internal/billing).
type Billing struct {
	// Provider is manual (the default: changes apply at once, nothing is charged) or external (a hosted checkout and
	// portal, completed by a signed webhook). CP_BILLING_PROVIDER.
	Provider string
	// CheckoutURL and PortalURL are the external provider's pages ({org}, {plan}, {interval}, {email}, {return} are
	// filled in). CP_BILLING_CHECKOUT_URL, CP_BILLING_PORTAL_URL.
	CheckoutURL, PortalURL string
	// WebhookSecret signs the external provider's webhook to POST /webhooks/billing. CP_BILLING_WEBHOOK_SECRET.
	WebhookSecret string
	// Rates price usage beyond the plan (CP_BILLING_RATES, JSON); none by default, so spend is zero.
	Rates billing.Rates
	// Issuer is the name and address printed on invoices (CP_BILLING_ISSUER).
	Issuer string
}

func (r *reader) loadBilling() Billing {
	b := Billing{
		Provider:      strings.ToLower(r.str("CP_BILLING_PROVIDER", "manual")),
		CheckoutURL:   r.str("CP_BILLING_CHECKOUT_URL", ""),
		PortalURL:     r.str("CP_BILLING_PORTAL_URL", ""),
		WebhookSecret: r.secret("CP_BILLING_WEBHOOK_SECRET"),
		Issuer:        r.str("CP_BILLING_ISSUER", "Transform"),
	}
	if raw := r.str("CP_BILLING_RATES", ""); raw != "" {
		if err := json.Unmarshal([]byte(raw), &b.Rates); err != nil {
			r.errs = append(r.errs, errors.New("CP_BILLING_RATES must be JSON like {\"egress_gb_cents\": 5}"))
		}
	}
	return b
}

func (b Billing) validate() []error {
	var errs []error
	switch b.Provider {
	case "manual":
	case "external":
		if !strings.HasPrefix(b.CheckoutURL, "https://") {
			errs = append(errs, errors.New("CP_BILLING_CHECKOUT_URL must be an https address with CP_BILLING_PROVIDER=external"))
		}
		if len(b.WebhookSecret) < 16 {
			errs = append(errs, errors.New("CP_BILLING_WEBHOOK_SECRET (at least 16 characters) is required with CP_BILLING_PROVIDER=external"))
		}
	default:
		errs = append(errs, errors.New("CP_BILLING_PROVIDER must be manual or external"))
	}
	if b.Rates.PerMillionRequests < 0 || b.Rates.PerGBOut < 0 || b.Rates.PerBuildMinute < 0 {
		errs = append(errs, errors.New("CP_BILLING_RATES must not be negative"))
	}
	return errs
}

// ProviderImpl is the configured provider.
func (b Billing) ProviderImpl() billing.Provider {
	if b.Provider == "external" {
		return billing.External{CheckoutURL: b.CheckoutURL, PortalURL: b.PortalURL}
	}
	return billing.Manual{}
}
