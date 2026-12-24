package billing_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/billing"
)

func TestWebhookSignaturesAreCheckedInFull(t *testing.T) {
	secret, body := []byte("s3cr3t-s3cr3t-s3cr3t"), []byte(`{"type":"card.updated","org":"acme"}`)
	sig := billing.Sign(secret, body)
	if !strings.HasPrefix(sig, "sha256=") || !billing.Verify(secret, body, sig) {
		t.Fatal("a good signature was refused")
	}
	for _, bad := range []string{"", sig[:len(sig)-1], strings.ToUpper(sig), billing.Sign([]byte("other"), body)} {
		if billing.Verify(secret, body, bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	if billing.Verify(secret, append(body, ' '), sig) {
		t.Error("a changed body passed")
	}
	if billing.Verify(nil, body, billing.Sign(nil, body)) {
		t.Error("no secret must accept nothing")
	}
}

func TestTheExternalProviderFillsItsAddressesAndEscapesThem(t *testing.T) {
	p := billing.External{CheckoutURL: "https://pay.example/c?o={org}&p={plan}&i={interval}&r={return}", PortalURL: "https://pay.example/p/{org}?e={email}"}
	res, err := p.Checkout(context.Background(), billing.Checkout{Org: billing.Org{Slug: "acme"}, Plan: "team", Interval: "year", ReturnURL: "https://cp.example/acme/settings/billing?checkout=success"})
	if err != nil || res.Completed || res.URL != "https://pay.example/c?o=acme&p=team&i=year&r=https%3A%2F%2Fcp.example%2Facme%2Fsettings%2Fbilling%3Fcheckout%3Dsuccess" {
		t.Fatalf("%+v %v", res, err)
	}
	if u, _ := p.Portal(context.Background(), billing.Org{Slug: "acme", Email: "a+b@x.example"}, "back"); u != "https://pay.example/p/acme?e=a%2Bb%40x.example" {
		t.Fatalf("%s", u)
	}
	if res, _ := (billing.Manual{}).Checkout(context.Background(), billing.Checkout{ReturnURL: "back"}); !res.Completed || res.URL != "back" {
		t.Fatalf("manual: %+v", res)
	}
}

func TestSpendIsUsageAtTheRates(t *testing.T) {
	r := billing.Rates{PerMillionRequests: 50, PerGBOut: 9, PerBuildMinute: 0.5}
	if got := r.Spent(billing.Usage{Requests: 2_000_000, BytesOut: 3_000_000_000, BuildMinutes: 10}); got != 100+27+5 {
		t.Fatalf("%d", got)
	}
	if got := (billing.Rates{}).Spent(billing.Usage{Requests: 1 << 40}); got != 0 {
		t.Fatalf("no rates: %d", got)
	}
}

func TestAnInvoiceIsAPDFThatSaysWhatItIsFor(t *testing.T) {
	doc := billing.RenderInvoice(billing.InvoiceDoc{Number: "TRF-2026-0007", Issued: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Status: "paid",
		OrgName: "Acme (Ünïcode)", OrgSlug: "acme", PlanName: "Pro", Interval: "year", AmountCents: 12000,
		PeriodStart: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)})
	for _, want := range []string{"%PDF-1.4", "(TRF-2026-0007)", "($120.00)", "(Pro plan, billed yearly)", "(Acme \\(?n?code\\) \\(acme\\))", "startxref", "%%EOF"} {
		if !bytes.Contains(doc, []byte(want)) {
			t.Errorf("missing %q", want)
		}
	}
	// The cross-reference offsets point at the objects.
	i := bytes.LastIndex(doc, []byte("startxref\n"))
	if !bytes.HasPrefix(doc[atoi(t, doc[i+10:])[0]:], []byte("xref")) {
		t.Fatal("startxref does not point at the xref table")
	}
}

func atoi(t *testing.T, b []byte) []int {
	t.Helper()
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return []int{n}
}
