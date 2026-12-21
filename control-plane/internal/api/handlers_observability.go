package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// Observability across an organization: the query engine behind the Query page (over the request log), notebooks of
// saved queries, and alert rules that the alert task checks every minute, recording alert.fired (timeline, webhooks,
// mail per preferences) and alert.resolved (webhooks).

// freeQueryRange is the longest range a plan without Observability Plus may query.
const freeQueryRange = 12 * time.Hour

func querySpec(q apigen.QuerySpec) (requestlog.Query, error) {
	out := requestlog.Query{Metric: q.Metric, Agg: q.Agg, By: q.By}
	raw, err := json.Marshal(q.Filter)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out.Filter); err != nil {
		return out, titled(errBadRequest("bad_query", "The filter could not be read."), "Bad query")
	}
	if out.By == nil {
		out.By = []string{}
	}
	return out, nil
}

// custom reports whether a query goes beyond what the read-only Query page of a plan without Observability Plus shows:
// any breakdown but by service, or any filter.
func custom(q requestlog.Query) bool {
	if len(q.Filter) > 0 {
		for _, g := range q.Filter {
			if len(g) > 0 {
				return true
			}
		}
	}
	return len(q.By) != 0 && (len(q.By) != 1 || q.By[0] != "service")
}

// queryScope is the service environments a query covers (one, those of an environment, or all) and their labels.
func (s *Server) queryScope(ctx context.Context, org uuid.UUID, serviceEnv, env *string) (requestlog.Scope, map[uuid.UUID]string, error) {
	envs, err := s.Store.ListOrgServiceEnvLabels(ctx, org)
	if err != nil {
		return requestlog.Scope{}, nil, err
	}
	sc := requestlog.Scope{OrgID: org, ServiceEnvIDs: []uuid.UUID{}}
	labels := map[uuid.UUID]string{}
	for _, e := range envs {
		labels[e.ID] = serviceLabel(e)
		if serviceEnv != nil && *serviceEnv != "" && *serviceEnv != e.ID.String() {
			continue
		}
		if env != nil && *env != "" && *env != e.EnvironmentName {
			continue
		}
		sc.ServiceEnvIDs = append(sc.ServiceEnvIDs, e.ID)
	}
	return sc, labels, nil
}

func toQueryResult(q requestlog.Query, r requestlog.QueryResult) apigen.QueryResult {
	out := apigen.QueryResult{Metric: q.Metric, Agg: q.Agg, By: q.By, From: r.From.Unix(), To: r.To.Unix(), Step: int(r.Step.Seconds()), Ts: r.TS}
	out.Rows = make([]struct {
		Key    map[string]string `json:"key"`
		Total  float64           `json:"total"`
		Values []float64         `json:"values"`
	}, 0, len(r.Rows))
	for _, row := range r.Rows {
		out.Rows = append(out.Rows, struct {
			Key    map[string]string `json:"key"`
			Total  float64           `json:"total"`
			Values []float64         `json:"values"`
		}{Key: row.Key, Total: row.Total, Values: row.Values})
	}
	return out
}

func (s *Server) RunObservabilityQuery(ctx context.Context, req apigen.RunObservabilityQueryRequestObject) (apigen.RunObservabilityQueryResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	b := req.Body
	q, err := querySpec(apigen.QuerySpec{Metric: b.Metric, Agg: b.Agg, By: b.By, Filter: b.Filter, ServiceEnv: b.ServiceEnv, Env: b.Env})
	if err != nil {
		return nil, err
	}
	if e := requestlog.QueryError(q); e != "" {
		return nil, titled(errBadRequest("bad_query", e), "Bad query")
	}
	to := time.Now().UTC()
	if b.To > 0 {
		to = time.Unix(b.To, 0).UTC()
	}
	from := to.Add(-freeQueryRange)
	if b.From > 0 {
		from = time.Unix(b.From, 0).UTC()
	}
	if !to.After(from) {
		return nil, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	if to.Sub(from) > 92*24*time.Hour {
		return nil, titled(errBadRequest("bad_range", "A range is at most 92 days."), "Bad range")
	}
	if to.Sub(from) > freeQueryRange+time.Minute || custom(q) {
		if err := s.plans().Require(ctx, a.Org.ID, entitlements.FeatureObservabilityPlus); err != nil {
			if re, ok := entitlements.IsRequired(err); ok {
				e := errPlanRequired(re)
				e.Detail = "Custom queries and ranges past 12 hours are part of Observability Plus."
				return nil, e
			}
			return nil, err
		}
	}
	if s.RequestLog == nil {
		return nil, errUnavailable("the request log is not configured on this control plane")
	}
	sc, labels, err := s.queryScope(ctx, a.Org.ID, b.ServiceEnv, b.Env)
	if err != nil {
		return nil, err
	}
	res, err := s.RequestLog.Run(ctx, sc, labels, q, from, to)
	if err != nil {
		return nil, err
	}
	return apigen.RunObservabilityQuery200JSONResponse(toQueryResult(q, res)), nil
}

// ------------------------------------------------------------------------------------------------- notebooks

func errNotebookNotFound() *Error {
	return titled(errNotFound("notebook_not_found", "This notebook does not exist, or was deleted."), "Notebook not found")
}

func notebookView(n db.Notebook) (apigen.Notebook, error) {
	out := apigen.Notebook{Id: n.ID.String(), Name: n.Name, CreatedBy: n.CreatedBy, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt, Cells: []apigen.NotebookCell{}}
	if err := json.Unmarshal(n.Cells, &out.Cells); err != nil {
		return out, err
	}
	if out.Cells == nil {
		out.Cells = []apigen.NotebookCell{}
	}
	return out, nil
}

// checkCells checks a notebook's cells (each a query the Query page could run) and returns them as stored.
func checkCells(cells []apigen.NotebookCell) ([]byte, error) {
	if len(cells) > 50 {
		return nil, titled(errBadRequest("bad_notebook", "A notebook has at most 50 cells."), "Too many cells")
	}
	for i, c := range cells {
		q, err := querySpec(c.Query)
		if err != nil {
			return nil, err
		}
		if e := requestlog.QueryError(q); e != "" || len(c.Title) > 200 {
			if e == "" {
				e = "the title is too long."
			}
			return nil, titled(errBadRequest("bad_query", fmt.Sprintf("Cell %d: %s", i+1, e)), "Bad query")
		}
	}
	if cells == nil {
		cells = []apigen.NotebookCell{}
	}
	return json.Marshal(cells)
}

// observabilityAllowance is how many notebooks or alerts the plan allows; zero is answered 403 with the dashboard's
// sentence.
func (s *Server) observabilityAllowance(ctx context.Context, org uuid.UUID, what string) (int, error) {
	p, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		return 0, err
	}
	n := p.Limits.Notebooks
	if what == "alerts" {
		n = p.Limits.Alerts
	}
	if n == 0 {
		word := "Notebooks"
		if what == "alerts" {
			word = "Alerts"
		}
		return 0, titled(errForbidden("plan_required", word+" are part of Observability Plus."), "Not in your plan")
	}
	return n, nil
}

func (s *Server) ListNotebooks(ctx context.Context, req apigen.ListNotebooksRequestObject) (apigen.ListNotebooksResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListNotebooks(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListNotebooks200JSONResponse{Items: []apigen.Notebook{}}
	for _, n := range rows {
		v, err := notebookView(n)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

func (s *Server) notebookOf(ctx context.Context, org uuid.UUID, raw string) (db.Notebook, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.Notebook{}, errNotebookNotFound()
	}
	n, err := s.Store.GetNotebook(ctx, db.GetNotebookParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.Notebook{}, errNotebookNotFound()
		}
		return db.Notebook{}, err
	}
	return n, nil
}

func (s *Server) GetNotebook(ctx context.Context, req apigen.GetNotebookRequestObject) (apigen.GetNotebookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	n, err := s.notebookOf(ctx, a.Org.ID, req.NotebookId)
	if err != nil {
		return nil, err
	}
	v, err := notebookView(n)
	if err != nil {
		return nil, err
	}
	return apigen.GetNotebook200JSONResponse(v), nil
}

func (s *Server) CreateNotebook(ctx context.Context, req apigen.CreateNotebookRequestObject) (apigen.CreateNotebookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	limit, err := s.observabilityAllowance(ctx, a.Org.ID, "notebooks")
	if err != nil {
		return nil, err
	}
	if req.Body.Name == nil || strings.TrimSpace(*req.Body.Name) == "" {
		return nil, titled(errBadRequest("bad_notebook", "Give the notebook a name."), "Name needed")
	}
	var cells []apigen.NotebookCell
	if req.Body.Cells != nil {
		cells = *req.Body.Cells
	}
	raw, err := checkCells(cells)
	if err != nil {
		return nil, err
	}
	var row db.Notebook
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockOrgObservability(ctx, a.Org.ID); err != nil {
			return err
		}
		n, err := q.CountNotebooks(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if limit >= 0 && n >= int64(limit) {
			return titled(errConflict("plan_limit", fmt.Sprintf("Your plan allows %d notebooks.", limit)), "Limit reached")
		}
		row, err = q.InsertNotebook(ctx, db.InsertNotebookParams{OrgID: a.Org.ID, Name: strings.TrimSpace(*req.Body.Name), CreatedBy: s.actorName(ctx, q, a.P), Cells: raw})
		return err
	})
	if err != nil {
		return nil, err
	}
	v, err := notebookView(row)
	if err != nil {
		return nil, err
	}
	return apigen.CreateNotebook201JSONResponse(v), nil
}

func (s *Server) UpdateNotebook(ctx context.Context, req apigen.UpdateNotebookRequestObject) (apigen.UpdateNotebookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	n, err := s.notebookOf(ctx, a.Org.ID, req.NotebookId)
	if err != nil {
		return nil, err
	}
	arg := db.UpdateNotebookParams{OrgID: a.Org.ID, ID: n.ID}
	if req.Body.Name != nil {
		name := strings.TrimSpace(*req.Body.Name)
		if name == "" {
			return nil, titled(errBadRequest("bad_notebook", "Give the notebook a name."), "Name needed")
		}
		arg.Name = &name
	}
	if req.Body.Cells != nil {
		if arg.Cells, err = checkCells(*req.Body.Cells); err != nil {
			return nil, err
		}
	}
	row, err := s.Store.UpdateNotebook(ctx, arg)
	if err != nil {
		return nil, err
	}
	v, err := notebookView(row)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateNotebook200JSONResponse(v), nil
}

func (s *Server) DeleteNotebook(ctx context.Context, req apigen.DeleteNotebookRequestObject) (apigen.DeleteNotebookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.NotebookId)
	if err != nil {
		return nil, errNotebookNotFound()
	}
	n, err := s.Store.DeleteNotebook(ctx, db.DeleteNotebookParams{OrgID: a.Org.ID, ID: id})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errNotebookNotFound()
	}
	return apigen.DeleteNotebook204Response{}, nil
}

// ------------------------------------------------------------------------------------------------- alerts

func errAlertNotFound() *Error {
	return titled(errNotFound("alert_not_found", "This alert does not exist, or was deleted."), "Alert not found")
}

func alertView(a db.Alert) (apigen.AlertRule, error) {
	out := apigen.AlertRule{Id: a.ID.String(), Name: a.Name, WindowMin: int(a.WindowMin), Op: apigen.AlertRuleOp(a.Op), Threshold: a.Threshold,
		Enabled: a.Enabled, State: apigen.AlertRuleState(a.State), LastFiredAt: a.LastFiredAt, CreatedAt: a.CreatedAt}
	if a.Value.Valid {
		v := a.Value.Float64
		out.Value = &v
	}
	if err := json.Unmarshal(a.Query, &out.Query); err != nil {
		return out, err
	}
	if out.Query.By == nil {
		out.Query.By = []string{}
	}
	if out.Query.Filter == nil {
		out.Query.Filter = apigen.ConditionGroups{}
	}
	return out, nil
}

func (s *Server) ListAlerts(ctx context.Context, req apigen.ListAlertsRequestObject) (apigen.ListAlertsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListAlerts(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListAlerts200JSONResponse{Items: []apigen.AlertRule{}}
	for _, r := range rows {
		v, err := alertView(r)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

func (s *Server) CreateAlert(ctx context.Context, req apigen.CreateAlertRequestObject) (apigen.CreateAlertResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	limit, err := s.observabilityAllowance(ctx, a.Org.ID, "alerts")
	if err != nil {
		return nil, err
	}
	b := req.Body
	if strings.TrimSpace(b.Name) == "" {
		return nil, titled(errBadRequest("bad_alert", "Give the alert a name."), "Name needed")
	}
	spec := b.Query
	spec.By = []string{} // an alert watches one number
	q, err := querySpec(spec)
	if err != nil {
		return nil, err
	}
	if e := requestlog.QueryError(q); e != "" {
		return nil, titled(errBadRequest("bad_query", e), "Bad query")
	}
	if math.IsNaN(b.Threshold) || math.IsInf(b.Threshold, 0) {
		return nil, titled(errBadRequest("bad_alert", "Set a threshold."), "Threshold needed")
	}
	if b.WindowMin < 1 || b.WindowMin > 1440 {
		return nil, titled(errBadRequest("bad_alert", "Window must be between 1 and 1440 minutes"), "Bad window")
	}
	op := "gt"
	if b.Op == "lt" {
		op = "lt"
	}
	if spec.Filter == nil {
		spec.Filter = apigen.ConditionGroups{}
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	var row db.Alert
	err = s.Store.WithTx(ctx, func(qq *db.Queries) error {
		if err := qq.LockOrgObservability(ctx, a.Org.ID); err != nil {
			return err
		}
		n, err := qq.CountAlerts(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if limit >= 0 && n >= int64(limit) {
			return titled(errConflict("plan_limit", fmt.Sprintf("Your plan allows %d alerts.", limit)), "Limit reached")
		}
		row, err = qq.InsertAlert(ctx, db.InsertAlertParams{OrgID: a.Org.ID, Name: strings.TrimSpace(b.Name), Query: raw,
			WindowMin: int32(b.WindowMin), Op: op, Threshold: b.Threshold}) //nolint:gosec // 1..1440
		if err != nil {
			return err
		}
		return s.audit(ctx, qq, a.Org.ID, a.P, "alert.created", "alert", row.ID.String(), map[string]any{"name": row.Name})
	})
	if err != nil {
		return nil, err
	}
	if checked, err := s.checkAlert(ctx, row.ID); err == nil {
		row = checked
	} else {
		s.Log.WarnContext(ctx, "check a new alert", "alert", row.ID, "err", err)
	}
	v, err := alertView(row)
	if err != nil {
		return nil, err
	}
	return apigen.CreateAlert201JSONResponse(v), nil
}

func (s *Server) UpdateAlert(ctx context.Context, req apigen.UpdateAlertRequestObject) (apigen.UpdateAlertResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.AlertId)
	if err != nil {
		return nil, errAlertNotFound()
	}
	row, err := s.Store.SetAlertEnabled(ctx, db.SetAlertEnabledParams{OrgID: a.Org.ID, ID: id, Enabled: req.Body.Enabled})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, errAlertNotFound()
		}
		return nil, err
	}
	if checked, err := s.checkAlert(ctx, row.ID); err == nil {
		row = checked
	}
	v, err := alertView(row)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateAlert200JSONResponse(v), nil
}

func (s *Server) DeleteAlert(ctx context.Context, req apigen.DeleteAlertRequestObject) (apigen.DeleteAlertResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.AlertId)
	if err != nil {
		return nil, errAlertNotFound()
	}
	n, err := s.Store.DeleteAlert(ctx, db.DeleteAlertParams{OrgID: a.Org.ID, ID: id})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errAlertNotFound()
	}
	return apigen.DeleteAlert204Response{}, nil
}

// RegisterAlertTasks adds the alert check, every minute.
func (s *Server) RegisterAlertTasks(r *background.Runner) {
	r.Add(background.Task{Name: "alerts", Every: time.Minute, Run: s.CheckAlerts})
}

// CheckAlerts checks every alert.
func (s *Server) CheckAlerts(ctx context.Context) error {
	rows, err := s.Store.ListAlertsToCheck(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range rows {
		if _, err := s.checkAlert(ctx, a.ID); err != nil {
			errs = append(errs, fmt.Errorf("alert %s: %w", a.ID, err))
		}
	}
	return errors.Join(errs...)
}

// alertSummary is the alert's sentence, as the dashboard writes it.
func alertSummary(name, metric, op string, threshold float64, window int32, value float64) string {
	label := map[string]string{"requests": "Requests Count", "errors": "Error Count (5xx)", "latency": "Response Time",
		"bytes_out": "Data Transfer Out", "bytes_in": "Data Transfer In", "cache_hits": "Cache Hits"}[metric]
	sym := ">"
	if op == "lt" {
		sym = "<"
	}
	return fmt.Sprintf("%s %s %g over %d min (now %d)", label, sym, threshold, window, int64(math.Round(value)))
}

// checkAlert evaluates one alert over its window and records what changed: alert.fired when it starts firing,
// alert.resolved when it stops.
func (s *Server) checkAlert(ctx context.Context, id uuid.UUID) (db.Alert, error) {
	var out db.Alert
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		a, err := q.LockAlert(ctx, id)
		if err != nil {
			return err
		}
		if !a.Enabled {
			out, err = q.RecordAlertCheck(ctx, db.RecordAlertCheckParams{ID: a.ID, State: "disabled", Value: a.Value})
			return err
		}
		var spec apigen.QuerySpec
		if err := json.Unmarshal(a.Query, &spec); err != nil {
			return err
		}
		rq, err := querySpec(spec)
		if err != nil {
			return err
		}
		rq.By = []string{}
		value := 0.0
		if s.RequestLog != nil {
			sc, labels, err := s.queryScope(ctx, a.OrgID, spec.ServiceEnv, spec.Env)
			if err != nil {
				return err
			}
			to := time.Now().UTC()
			res, err := s.RequestLog.Run(ctx, sc, labels, rq, to.Add(-time.Duration(a.WindowMin)*time.Minute), to)
			if err != nil {
				return err
			}
			if len(res.Rows) > 0 {
				value = res.Rows[0].Total
			}
		}
		firing := (a.Op == "gt" && value > a.Threshold) || (a.Op == "lt" && value < a.Threshold)
		state := "ok"
		if firing {
			state = "firing"
		}
		arg := db.RecordAlertCheckParams{ID: a.ID, State: state, Value: pgtype.Float8{Float64: value, Valid: true}}
		summary := alertSummary(a.Name, spec.Metric, a.Op, a.Threshold, a.WindowMin, value)
		payload := map[string]any{"alert_id": a.ID.String(), "alert": a.Name, "name": a.Name, "summary": summary, "message": summary,
			"value": value, "threshold": a.Threshold}
		var se uuid.UUID
		if spec.ServiceEnv != nil {
			if parsed, err := uuid.Parse(*spec.ServiceEnv); err == nil {
				if _, err := q.GetServiceEnvForOrg(ctx, db.GetServiceEnvForOrgParams{OrgID: a.OrgID, ID: parsed}); err == nil {
					se = parsed
				}
			}
		}
		switch {
		case firing && a.State != "firing":
			now := time.Now().UTC()
			arg.FiredAt = &now
			if _, err := events.Record(ctx, q, events.Event{OrgID: a.OrgID, ServiceEnvID: se, Kind: events.AlertFired, Actor: events.System, Payload: payload}); err != nil {
				return err
			}
		case !firing && a.State == "firing":
			if err := webhooks.Emit(ctx, q, webhooks.Event{OrgID: a.OrgID, Kind: webhooks.AlertResolved, ServiceEnvID: se, Payload: payload}); err != nil {
				return err
			}
		}
		out, err = q.RecordAlertCheck(ctx, arg)
		return err
	})
	return out, err
}
