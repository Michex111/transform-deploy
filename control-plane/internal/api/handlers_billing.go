package api

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/billing"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Billing of a team: its plan's price, the subscription and card, checkout, the provider's portal, cancelling, the
// spend limit, and invoices. Prices are plan data (plans.price_cents, annual_price_cents); the provider is
// internal/billing's.

// billingPage is the dashboard's billing page, where a provider sends the browser back to.
func billingPage(slug, query string) string { return "/" + slug + "/settings/billing" + query }

// priceList is every plan with its price, smallest first.
func (s *Server) priceList(ctx context.Context) ([]db.Plan, error) { return s.Store.ListPlans(ctx) }

func (s *Server) billingView(ctx context.Context, org db.Org) (apigen.Billing, error) {
	acct, err := s.Store.EnsureBillingAccount(ctx, org.ID)
	if err != nil {
		return apigen.Billing{}, err
	}
	plans, err := s.priceList(ctx)
	if err != nil {
		return apigen.Billing{}, err
	}
	out := apigen.Billing{Plan: org.PlanID, BillingEmail: acct.BillingEmail, Interval: apigen.BillingIntervalMonth, Catalog: []apigen.CatalogPlan{}}
	var cur db.Plan
	for _, p := range plans {
		out.Catalog = append(out.Catalog, apigen.CatalogPlan{Plan: p.ID, Name: p.Name, PriceCents: int(p.PriceCents), AnnualPriceCents: int(p.AnnualPriceCents)})
		if p.ID == org.PlanID {
			cur = p
		}
	}
	out.PlanName, out.PriceCents = cur.Name, int(cur.PriceCents)
	if cur.PriceCents > 0 {
		if acct.Interval == "year" {
			out.Interval, out.PriceCents = apigen.BillingIntervalYear, int(cur.AnnualPriceCents)
		}
		out.RenewsAt = acct.RenewsAt
		if acct.CardBrand != nil && acct.CardLast4 != nil {
			out.PaymentMethod = &apigen.PaymentMethod{Brand: *acct.CardBrand, Last4: *acct.CardLast4,
				ExpMonth: int(acct.CardExpMonth.Int32), ExpYear: int(acct.CardExpYear.Int32)}
		}
	}
	return out, nil
}

func (s *Server) GetBilling(ctx context.Context, req apigen.GetBillingRequestObject) (apigen.GetBillingResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	out, err := s.billingView(ctx, a.Org)
	if err != nil {
		return nil, err
	}
	return apigen.GetBilling200JSONResponse(out), nil
}

func (s *Server) UpdateBilling(ctx context.Context, req apigen.UpdateBillingRequestObject) (apigen.UpdateBillingResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	email := strings.TrimSpace(string(req.Body.BillingEmail))
	if email == "" || !strings.Contains(email, "@") {
		return nil, titled(errUnprocessable("bad_email", "Enter an address like billing@example.com."), "Bad email")
	}
	if _, err := s.Store.EnsureBillingAccount(ctx, a.Org.ID); err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.SetBillingEmail(ctx, db.SetBillingEmailParams{OrgID: a.Org.ID, BillingEmail: email}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "billing.email", "org", a.Org.ID.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	out, err := s.billingView(ctx, a.Org)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateBilling200JSONResponse(out), nil
}

// subscribe records a paid subscription: the plan, its interval and renewal, and an invoice for the period. It is how
// both a completed checkout (Manual, at once) and a provider's checkout.completed webhook land.
func (s *Server) subscribe(ctx context.Context, q *db.Queries, org db.Org, target db.Plan, interval, provider, status string, actor *auth.Principal) error {
	ent, err := entitlements.FromRow(target)
	if err != nil {
		return err
	}
	if org.PlanID != target.ID {
		if err := s.applyPlan(ctx, q, org, ent, actor, map[string]any{"interval": interval, "via": "checkout"}); err != nil {
			return err
		}
	}
	acct, err := q.EnsureBillingAccount(ctx, org.ID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	end, amount := now.AddDate(0, 1, 0), int32(target.PriceCents)
	if interval == "year" {
		end, amount = now.AddDate(1, 0, 0), target.AnnualPriceCents*12
	}
	if err := q.SetSubscription(ctx, db.SetSubscriptionParams{OrgID: org.ID, Interval: interval, RenewsAt: &end, Provider: provider}); err != nil {
		return err
	}
	_, err = q.InsertInvoice(ctx, db.InsertInvoiceParams{OrgID: org.ID, AmountCents: amount, Status: status, PlanID: target.ID,
		PlanName: target.Name, Interval: interval, PeriodStart: now, PeriodEnd: end, BilledTo: acct.BillingEmail})
	return err
}

func (s *Server) StartCheckout(ctx context.Context, req apigen.StartCheckoutRequestObject) (apigen.StartCheckoutResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	plans, err := s.priceList(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(plans, func(p db.Plan) bool { return p.ID == req.Body.Plan && p.PriceCents > 0 })
	if i < 0 {
		return nil, titled(errUnprocessable("bad_plan", "Choose a paid plan."), "Bad plan")
	}
	target, interval := plans[i], string(req.Body.Interval)
	acct, err := s.Store.EnsureBillingAccount(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	if a.Org.PlanID == target.ID && acct.Interval == interval {
		return nil, titled(errConflict("already_on_plan", "This team is already on "+target.Name+"."), "Already on it")
	}
	prov := s.billing()
	res, err := prov.Checkout(ctx, billing.Checkout{
		Org: billing.Org{ID: a.Org.ID, Slug: a.Org.Slug, Email: acct.BillingEmail}, Plan: target.ID, Interval: interval,
		ReturnURL: s.Cfg.Origin() + billingPage(a.Org.Slug, "?checkout=success"),
	})
	if err != nil {
		return nil, errUnavailable("the payment provider could not be reached: " + err.Error())
	}
	if !res.Completed {
		if err := s.audit(ctx, s.Store.Queries, a.Org.ID, a.P, "billing.checkout_started", "org", a.Org.ID.String(),
			map[string]any{"plan": target.ID, "interval": interval}); err != nil {
			return nil, err
		}
		return apigen.StartCheckout200JSONResponse{Url: res.URL}, nil
	}
	// No hosted checkout (the manual provider): the change is done now. Nothing was charged, so the invoice is open.
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		return s.subscribe(ctx, q, a.Org, target, interval, prov.Name(), "open", a.P)
	})
	if err != nil {
		return nil, err
	}
	return apigen.StartCheckout200JSONResponse{Url: billingPage(a.Org.Slug, "?checkout=success")}, nil
}

func (s *Server) OpenBillingPortal(ctx context.Context, req apigen.OpenBillingPortalRequestObject) (apigen.OpenBillingPortalResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	acct, err := s.Store.EnsureBillingAccount(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	back := billingPage(a.Org.Slug, "?portal=1")
	u, err := s.billing().Portal(ctx, billing.Org{ID: a.Org.ID, Slug: a.Org.Slug, Email: acct.BillingEmail}, s.Cfg.Origin()+back)
	if err != nil {
		return nil, errUnavailable("the payment provider could not be reached: " + err.Error())
	}
	if u == s.Cfg.Origin()+back {
		u = back // no portal of its own: the dashboard's page, as a path
	}
	return apigen.OpenBillingPortal200JSONResponse{Url: u}, nil
}

// freePlan is the smallest plan with no price: where cancelling leads.
func freePlan(plans []db.Plan) (db.Plan, bool) {
	for _, p := range plans { // smallest first
		if p.PriceCents == 0 {
			return p, true
		}
	}
	return db.Plan{}, false
}

// cancelTo moves the team back to the free plan and ends its subscription.
func (s *Server) cancelTo(ctx context.Context, q *db.Queries, org db.Org, actor *auth.Principal) error {
	plans, err := q.ListPlans(ctx)
	if err != nil {
		return err
	}
	free, ok := freePlan(plans)
	if !ok {
		return errors.New("billing: no free plan to go back to")
	}
	ent, err := entitlements.FromRow(free)
	if err != nil {
		return err
	}
	if err := s.applyPlan(ctx, q, org, ent, actor, map[string]any{"via": "cancel"}); err != nil {
		return err
	}
	if _, err := q.EnsureBillingAccount(ctx, org.ID); err != nil {
		return err
	}
	return q.ClearSubscription(ctx, org.ID)
}

func (s *Server) CancelSubscription(ctx context.Context, req apigen.CancelSubscriptionRequestObject) (apigen.CancelSubscriptionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	plans, err := s.priceList(ctx)
	if err != nil {
		return nil, err
	}
	if free, ok := freePlan(plans); !ok || a.Org.PlanID == free.ID {
		return nil, titled(errConflict("nothing_to_cancel", "This team is on "+free.Name+"."), "Nothing to cancel")
	}
	if err := s.billing().Cancel(ctx, billing.Org{ID: a.Org.ID, Slug: a.Org.Slug}); err != nil {
		return nil, errUnavailable("the payment provider could not be reached: " + err.Error())
	}
	if err := s.Store.WithTx(ctx, func(q *db.Queries) error { return s.cancelTo(ctx, q, a.Org, a.P) }); err != nil {
		return nil, err
	}
	org, err := s.Store.GetOrg(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.billingView(ctx, org)
	if err != nil {
		return nil, err
	}
	return apigen.CancelSubscription200JSONResponse(out), nil
}

// ------------------------------------------------------------------------------------------------------- spend

// spentCents is what the team's usage beyond the plan costs this period, at the configured rates.
func (s *Server) spentCents(ctx context.Context, q *db.Queries, org uuid.UUID, since time.Time) (int64, error) {
	r := s.Cfg.Billing.Rates
	if r == (billing.Rates{}) {
		return 0, nil // nothing is priced
	}
	u, err := q.SumOrgUsageSince(ctx, db.SumOrgUsageSinceParams{OrgID: org, Since: since})
	if err != nil {
		return 0, err
	}
	return r.Spent(billing.Usage{Requests: u.Requests, BytesOut: u.BytesOut, BuildMinutes: u.BuildMinutes}), nil
}

func (s *Server) spendView(ctx context.Context, org uuid.UUID) (apigen.SpendSettings, error) {
	acct, err := s.Store.EnsureBillingAccount(ctx, org)
	if err != nil {
		return apigen.SpendSettings{}, err
	}
	spent, err := s.spentCents(ctx, s.Store.Queries, org, acct.PeriodStart)
	if err != nil {
		return apigen.SpendSettings{}, err
	}
	out := apigen.SpendSettings{PauseAtLimit: acct.PauseAtLimit, SpentCents: int(spent), Alerts: []apigen.SpendSettingsAlerts{}}
	if acct.SpendLimitCents.Valid {
		v := int(acct.SpendLimitCents.Int32)
		out.LimitCents = &v
	}
	for _, a := range acct.SpendAlerts {
		out.Alerts = append(out.Alerts, apigen.SpendSettingsAlerts(a))
	}
	return out, nil
}

func (s *Server) GetSpend(ctx context.Context, req apigen.GetSpendRequestObject) (apigen.GetSpendResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	out, err := s.spendView(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetSpend200JSONResponse(out), nil
}

func (s *Server) SetSpend(ctx context.Context, req apigen.SetSpendRequestObject) (apigen.SetSpendResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	plans, err := s.priceList(ctx)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(plans, func(p db.Plan) bool { return p.ID == a.Org.PlanID }); i < 0 || plans[i].PriceCents == 0 {
		re := &entitlements.RequiredError{What: "spend_management", Current: a.Org.PlanID,
			Detail: "Hobby has no paid usage, so there is nothing to limit. Spend management is part of Pro."}
		for _, p := range plans {
			if p.PriceCents > 0 {
				re.Required = p.ID
				break
			}
		}
		e := errPlanRequired(re)
		e.Detail, e.Title = re.Detail, "Not in this plan"
		return nil, e
	}
	b := req.Body
	if b.PauseAtLimit && b.LimitCents == nil {
		return nil, titled(errUnprocessable("no_limit", "Set a limit first, or turn pausing off."), "No limit to pause at")
	}
	alerts := []int32{}
	for _, x := range b.Alerts { // the request validator allows only 50, 75 and 100
		if a := int32(min(max(int(x), 0), 100)); !slices.Contains(alerts, a) {
			alerts = append(alerts, a)
		}
	}
	slices.Sort(alerts)
	limit := pgtype.Int4{}
	if b.LimitCents != nil {
		if *b.LimitCents > math.MaxInt32 {
			return nil, titled(errUnprocessable("bad_limit", "The limit is too large."), "Bad limit")
		}
		limit = pgtype.Int4{Int32: int32(*b.LimitCents), Valid: true} //nolint:gosec // bounded just above
	}
	if _, err := s.Store.EnsureBillingAccount(ctx, a.Org.ID); err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.SetSpend(ctx, db.SetSpendParams{OrgID: a.Org.ID, SpendLimitCents: limit, SpendAlerts: alerts, PauseAtLimit: b.PauseAtLimit}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "billing.spend", "org", a.Org.ID.String(), map[string]any{"limit_cents": b.LimitCents, "pause_at_limit": b.PauseAtLimit})
	})
	if err != nil {
		return nil, err
	}
	// A raised or removed limit lifts a pause at once.
	if err := s.checkSpend(ctx, a.Org.ID); err != nil {
		return nil, err
	}
	out, err := s.spendView(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.SetSpend200JSONResponse(out), nil
}

// ------------------------------------------------------------------------------------------------------- invoices

func invoiceView(slug string, inv db.Invoice) apigen.Invoice {
	return apigen.Invoice{Id: inv.ID.String(), Number: inv.Number, Date: inv.IssuedAt, AmountCents: int(inv.AmountCents),
		Status: apigen.InvoiceStatus(inv.Status), PdfUrl: "/api/v1/orgs/" + slug + "/invoices/" + inv.ID.String() + "/pdf"}
}

func (s *Server) ListInvoices(ctx context.Context, req apigen.ListInvoicesRequestObject) (apigen.ListInvoicesResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListInvoices(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListInvoices200JSONResponse{Items: make([]apigen.Invoice, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, invoiceView(a.Org.Slug, r))
	}
	return out, nil
}

func (s *Server) GetInvoicePdf(ctx context.Context, req apigen.GetInvoicePdfRequestObject) (apigen.GetInvoicePdfResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("invoice_not_found", "There is no such invoice."), "Invoice not found")
	id, err := uuid.Parse(req.InvoiceId)
	if err != nil {
		return nil, notFound
	}
	inv, err := s.Store.GetInvoice(ctx, db.GetInvoiceParams{OrgID: a.Org.ID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, notFound
		}
		return nil, err
	}
	doc := billing.RenderInvoice(billing.InvoiceDoc{Number: inv.Number, Issued: inv.IssuedAt, Status: inv.Status,
		OrgName: a.Org.Name, OrgSlug: a.Org.Slug, BilledTo: inv.BilledTo, PlanName: inv.PlanName, Interval: inv.Interval,
		PeriodStart: inv.PeriodStart, PeriodEnd: inv.PeriodEnd, AmountCents: int64(inv.AmountCents), Issuer: s.Cfg.Billing.Issuer})
	return apigen.GetInvoicePdf200ApplicationpdfResponse{Body: bytes.NewReader(doc), ContentLength: int64(len(doc))}, nil
}
