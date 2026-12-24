package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/billing"
	"transform-deploy/control-plane/internal/notify"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// RegisterBillingTasks adds the periodic billing work: spend alerts and pauses, and plan usage warnings.
func (s *Server) RegisterBillingTasks(r *background.Runner) {
	r.Add(background.Task{Name: "billing-spend", Every: 5 * time.Minute, Run: s.CheckAllSpend})
	r.Add(background.Task{Name: "usage-threshold", Every: 15 * time.Minute, Run: s.CheckUsageThresholds})
}

// CheckAllSpend runs checkSpend for every team with a spend limit or a pause.
func (s *Server) CheckAllSpend(ctx context.Context) error {
	rows, err := s.Store.ListBillingAccountsWithLimits(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		if err := s.checkSpend(ctx, r.OrgID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// checkSpend starts a new period at the start of each month, sends the spend alerts a team chose as its usage crosses
// them, and pauses the team's sites when it reached its limit and asked to be paused, or lifts a pause that no longer
// holds.
func (s *Server) checkSpend(ctx context.Context, org uuid.UUID) error {
	return s.Store.WithTx(ctx, func(q *db.Queries) error {
		acct, err := q.EnsureBillingAccount(ctx, org)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		if acct.PeriodStart.Before(month) {
			if err := q.StartSpendPeriod(ctx, db.StartSpendPeriodParams{OrgID: org, PeriodStart: month}); err != nil {
				return err
			}
			if acct, err = q.GetBillingAccount(ctx, org); err != nil {
				return err
			}
		}
		spent, err := s.spentCents(ctx, q, org, acct.PeriodStart)
		if err != nil {
			return err
		}
		reached := acct.SpendLimitCents.Valid && spent >= int64(acct.SpendLimitCents.Int32)
		if acct.SpendLimitCents.Valid {
			limit := int64(acct.SpendLimitCents.Int32)
			var crossed []int32
			for _, pct := range acct.SpendAlerts {
				if !slices.Contains(acct.SpendAlerted, pct) && spent*100 >= limit*int64(pct) {
					crossed = append(crossed, pct)
				}
			}
			if len(crossed) > 0 {
				if err := q.MarkSpendAlerted(ctx, db.MarkSpendAlertedParams{OrgID: org, Column2: crossed}); err != nil {
					return err
				}
				top := slices.Max(crossed)
				if err := s.usageAlert(ctx, q, org, "spend", int(top),
					fmt.Sprintf("The team has spent %d%% of its spend limit this month ($%d.%02d of $%d.%02d).", top, spent/100, spent%100, limit/100, limit%100)); err != nil {
					return err
				}
			}
		}
		switch shouldPause := reached && acct.PauseAtLimit; {
		case shouldPause && acct.PausedAt == nil:
			if err := q.SetPaused(ctx, db.SetPausedParams{OrgID: org, PausedAt: &now}); err != nil {
				return err
			}
			return s.auditSystem(ctx, q, org, "billing.paused", "org", org.String(), map[string]any{"spent_cents": spent})
		case !shouldPause && acct.PausedAt != nil:
			if err := q.SetPaused(ctx, db.SetPausedParams{OrgID: org}); err != nil {
				return err
			}
			return s.auditSystem(ctx, q, org, "billing.resumed", "org", org.String(), map[string]any{"spent_cents": spent})
		}
		return nil
	})
}

// usageAlert tells the team's owners and admins that it is near a limit: the usage.threshold webhook, and mail to
// those whose preferences ask for it.
func (s *Server) usageAlert(ctx context.Context, q *db.Queries, org uuid.UUID, what string, percent int, text string) error {
	if err := webhooks.Emit(ctx, q, webhooks.Event{OrgID: org, Kind: webhooks.UsageThreshold,
		Payload: map[string]any{"what": what, "percent": percent, "message": text}}); err != nil {
		return err
	}
	o, err := q.GetOrg(ctx, org)
	if err != nil {
		return err
	}
	people, err := q.ListOrgAdminsEmails(ctx, org)
	if err != nil {
		return err
	}
	for _, p := range people {
		prefs, err := s.NotificationPrefsOf(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if !prefs.Prefs.Usage80.Email || p.Email == nil {
			continue
		}
		if err := notify.Queue(ctx, q, s.Log, notify.Message{OrgID: org, Kind: notify.KindUsage80, To: *p.Email,
			Subject: o.Name + " is close to a limit",
			Body:    text + "\n\nSee " + s.Cfg.Origin() + "/" + o.Slug + "/usage for the details.\n"}); err != nil && !errors.Is(err, notify.ErrBadAddress) {
			return err
		}
	}
	return nil
}

// CheckUsageThresholds warns each team, once a day for each limit, when what it uses reaches 80% of what its plan
// allows (the Usage page's meters turn amber at the same line).
func (s *Server) CheckUsageThresholds(ctx context.Context) error {
	ids, err := s.Store.ListOrgIDs(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, org := range ids {
		if err := s.checkUsage(ctx, org); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", org, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Server) checkUsage(ctx context.Context, org uuid.UUID) error {
	p, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil
		}
		return err
	}
	l := p.Limits
	services, err := s.Store.CountActiveServices(ctx, org)
	if err != nil {
		return err
	}
	domains, err := s.Store.CountOrgCustomDomains(ctx, org)
	if err != nil {
		return err
	}
	builds, err := s.Store.CountBuildsInLastDay(ctx, org)
	if err != nil {
		return err
	}
	type meter struct {
		what, label string
		used, cap   int64
	}
	meters := []meter{
		{"services", "services", services, int64(l.MaxServices)},
		{"domains", "custom domains", domains, int64(l.MaxDomains)},
		{"builds_per_day", "builds in 24 hours", builds, int64(l.BuildsPerDay)},
	}
	return s.Store.WithTx(ctx, func(q *db.Queries) error {
		for _, m := range meters {
			if m.cap <= 0 || m.used*100 < m.cap*80 {
				continue
			}
			n, err := q.MarkUsageAlerted(ctx, db.MarkUsageAlertedParams{OrgID: org, What: m.what})
			if err != nil {
				return err
			}
			if n == 0 {
				continue // already said today
			}
			pct := int(m.used * 100 / m.cap)
			if err := s.usageAlert(ctx, q, org, m.what, pct,
				fmt.Sprintf("The team uses %d of the %d %s its %s plan allows (%d%%).", m.used, m.cap, m.label, p.Name, pct)); err != nil {
				return err
			}
		}
		return nil
	})
}

// BillingWebhook takes what an external payment provider says happened (POST /webhooks/billing): a completed checkout
// moves the team to its plan, a cancelled subscription back to the free plan, an updated card is shown on the billing
// page. The body is signed with CP_BILLING_WEBHOOK_SECRET (X-Transform-Billing-Signature: sha256=<hex HMAC>); without
// the secret nothing is accepted.
func (s *Server) BillingWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !billing.Verify([]byte(s.Cfg.Billing.WebhookSecret), body, r.Header.Get("X-Transform-Billing-Signature")) {
		s.Rates.authFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var ev billing.Event
	if err := json.Unmarshal(body, &ev); err != nil || ev.Org == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	org, err := s.Store.GetOrgBySlug(ctx, ev.Org)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			http.Error(w, "unknown organization", http.StatusNotFound)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		switch ev.Type {
		case "checkout.completed":
			plans, err := q.ListPlans(ctx)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(plans, func(p db.Plan) bool { return p.ID == ev.Plan && p.PriceCents > 0 })
			if i < 0 || (ev.Interval != "month" && ev.Interval != "year") {
				return errBadRequest("bad_event", "a checkout needs a paid plan and an interval")
			}
			if err := s.subscribe(ctx, q, org, plans[i], ev.Interval, "external", "paid", nil); err != nil {
				return err
			}
		case "subscription.canceled":
			if err := s.cancelTo(ctx, q, org, nil); err != nil {
				return err
			}
		case "card.updated":
		default:
			return errBadRequest("bad_event", "unknown event type")
		}
		if c := ev.Card; c != nil && len(c.Last4) == 4 && strings.Trim(c.Last4, "0123456789") == "" {
			if _, err := q.EnsureBillingAccount(ctx, org.ID); err != nil {
				return err
			}
			brand := c.Brand
			if len(brand) > 32 {
				brand = brand[:32]
			}
			return q.SetCard(ctx, db.SetCardParams{OrgID: org.ID, CardBrand: &brand, CardLast4: &c.Last4,
				CardExpMonth: int4(c.ExpMonth), CardExpYear: int4(c.ExpYear)})
		}
		return nil
	})
	var ae *Error
	switch {
	case errors.As(err, &ae):
		http.Error(w, ae.Detail, ae.Status)
	case err != nil:
		s.Log.ErrorContext(ctx, "billing webhook", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func int4(v int) pgtype.Int4 { return pgtype.Int4{Int32: int32(min(max(v, 0), 9999)), Valid: v > 0} }
