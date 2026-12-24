package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/tests/support"
)

type queryResult struct {
	Metric, Agg string
	Step        int
	TS          []int64 `json:"ts"`
	Rows        []struct {
		Key    map[string]string
		Total  float64
		Values []float64
	}
}

func (w *world) seedRequests(t *testing.T, at time.Time) (api, web string) {
	t.Helper()
	a := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	b := support.SeedServiceEnv(t, w.app, w.alphaProject, "web", "production")
	token := addEdge(t, w.app, "edge-q")
	rec := func(se string, path string, status, ms int, w int) requestlog.Record {
		id := a
		if se == "web" {
			id = b
		}
		return requestlog.Record{TS: at.UnixMilli(), ServiceEnvID: id, Host: se + ".example.org", Path: path, Route: path, Method: "GET", Status: status, MS: ms, W: w}
	}
	recs := []requestlog.Record{rec("api", "/a", 200, 10, 3), rec("api", "/a", 500, 100, 1), rec("api", "/b", 200, 20, 1), rec("web", "/", 200, 30, 2)}
	if r := postRecords(w.app, token, recs...); r.Status != 200 {
		t.Fatalf("records: %d %s", r.Status, r.Body)
	}
	return a.String(), b.String()
}

// The query engine reads the request log: metrics, aggregations, breakdowns and filters, and what a plan without
// Observability Plus may run.
func TestObservabilityQueries(t *testing.T) {
	w := newWorld(t)
	apiEnv, _ := w.seedRequests(t, time.Now().Add(-time.Hour))
	now := time.Now().Unix()
	query := func(by *actor, body map[string]any) (*support.Reply, queryResult) {
		body["from"], body["to"] = now-6*3600, now
		if _, ok := body["filter"]; !ok {
			body["filter"] = []any{}
		}
		r := by.Do("POST", "/api/v1/orgs/alpha/observability/query", body)
		var res queryResult
		r.JSON(&res)
		return r, res
	}
	r, res := query(w.viewer, map[string]any{"metric": "requests", "agg": "sum", "by": []string{"service"}})
	if r.Status != 200 || len(res.Rows) != 2 || res.Rows[0].Key["service"] != "api · production" || res.Rows[0].Total != 5 || res.Rows[1].Total != 2 ||
		len(res.TS) != 45 || len(res.Rows[0].Values) != 45 || res.Step != 480 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r, _ := query(w.viewer, map[string]any{"metric": "latency", "agg": "sum", "by": []string{}}); r.Status != 400 || !strings.Contains(r.Body, "Response Time cannot be combined with “sum”.") {
		t.Fatalf("bad agg: %d %s", r.Status, r.Body)
	}
	if r, _ := query(w.viewer, map[string]any{"metric": "requests", "agg": "sum", "by": []string{"status"}}); r.Status != 402 || !strings.Contains(r.Body, "Observability Plus") {
		t.Fatalf("custom on hobby: %d %s", r.Status, r.Body)
	}
	long := map[string]any{"metric": "requests", "agg": "sum", "by": []string{"service"}, "filter": []any{}, "from": now - 48*3600, "to": now}
	if r := w.viewer.Do("POST", "/api/v1/orgs/alpha/observability/query", long); r.Status != 402 {
		t.Fatalf("48 hours on hobby: %d", r.Status)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	r, res = query(w.viewer, map[string]any{"metric": "errors", "agg": "sum", "by": []string{"path", "status"}, "service_env": apiEnv})
	if r.Status != 200 || len(res.Rows) != 3 || res.Rows[0].Key["path"] != "/a" || res.Rows[0].Key["status"] != "500" || res.Rows[0].Total != 1 || res.Rows[1].Total != 0 {
		t.Fatalf("errors by path and status: %d %s", r.Status, r.Body)
	}
	filter := [][]map[string]string{{{"id": "f", "attr": "status", "op": "eq", "value": "200"}, {"id": "g", "attr": "path", "op": "starts", "value": "/a"}}}
	r, res = query(w.viewer, map[string]any{"metric": "requests", "agg": "sum", "by": []string{}, "filter": filter})
	if r.Status != 200 || len(res.Rows) != 1 || res.Rows[0].Total != 3 {
		t.Fatalf("filtered: %d %s", r.Status, r.Body)
	}
	r, res = query(w.viewer, map[string]any{"metric": "latency", "agg": "max", "by": []string{"service"}, "filter": [][]map[string]string{{{"id": "f", "attr": "service", "op": "eq", "value": "api · production"}}}})
	if r.Status != 200 || len(res.Rows) != 1 || res.Rows[0].Total != 100 {
		t.Fatalf("latency of a service: %d %s", r.Status, r.Body)
	}
	if r := w.otherOwner.Do("POST", "/api/v1/orgs/bravo/observability/query", map[string]any{"metric": "requests", "agg": "sum", "by": []string{"service"}, "filter": []any{}, "from": now - 3600, "to": now}); r.Status != 200 || strings.Contains(r.Body, "api · production") {
		t.Fatalf("another team saw alpha's requests: %d %s", r.Status, r.Body)
	}
}

func TestNotebooksAndAlerts(t *testing.T) {
	w := newWorld(t)
	base := "/api/v1/orgs/alpha/observability"
	cell := map[string]any{"id": "c1", "title": "Errors", "query": map[string]any{"metric": "errors", "agg": "sum", "by": []string{"service"}, "filter": []any{}}}
	if r := w.dev.Do("POST", base+"/notebooks", map[string]any{"name": "Ops", "cells": []any{cell}}); r.Status != 403 || !strings.Contains(r.Body, "Notebooks are part of Observability Plus.") {
		t.Fatalf("hobby notebook: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	r := w.dev.Do("POST", base+"/notebooks", map[string]any{"name": "Ops", "cells": []any{cell}})
	if r.Status != 201 || !strings.Contains(r.Body, `"created_by":"dana"`) {
		t.Fatalf("notebook: %d %s", r.Status, r.Body)
	}
	var nb struct{ ID string }
	r.JSON(&nb)
	if r := w.dev.Do("PUT", base+"/notebooks/"+nb.ID, map[string]any{"name": "Operations"}); r.Status != 200 || !strings.Contains(r.Body, `"name":"Operations"`) || !strings.Contains(r.Body, `"title":"Errors"`) {
		t.Fatalf("rename keeps the cells: %d %s", r.Status, r.Body)
	}
	bad := map[string]any{"id": "c2", "title": "x", "query": map[string]any{"metric": "nope", "agg": "sum", "by": []string{}, "filter": []any{}}}
	if r := w.dev.Do("PUT", base+"/notebooks/"+nb.ID, map[string]any{"cells": []any{cell, bad}}); r.Status != 400 || !strings.Contains(r.Body, "Cell 2: Unknown metric.") {
		t.Fatalf("bad cell: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", base+"/notebooks/"+nb.ID, nil); r.Status != 200 {
		t.Fatalf("get: %d", r.Status)
	}
	if r := w.viewer.Do("DELETE", base+"/notebooks/"+nb.ID, nil); r.Status != 403 {
		t.Fatalf("viewer delete: %d", r.Status)
	}
	if r := w.dev.Do("DELETE", base+"/notebooks/"+nb.ID, nil); r.Status != 204 {
		t.Fatalf("delete: %d", r.Status)
	}
	if r := w.dev.Do("GET", base+"/notebooks/"+nb.ID, nil); r.Status != 404 {
		t.Fatalf("after delete: %d", r.Status)
	}

	// An alert on 5xx in the last 30 minutes fires when it is made, once, and resolves when the errors age out.
	apiEnv, _ := w.seedRequests(t, time.Now().Add(-5*time.Minute))
	alert := map[string]any{"name": "API errors", "window_min": 30, "op": "gt", "threshold": 0,
		"query": map[string]any{"metric": "errors", "agg": "sum", "by": []string{"service"}, "filter": []any{}, "service_env": apiEnv}}
	r = w.dev.Do("POST", base+"/alerts", alert)
	if r.Status != 201 || !strings.Contains(r.Body, `"state":"firing"`) || !strings.Contains(r.Body, `"value":1`) || !strings.Contains(r.Body, `"by":[]`) {
		t.Fatalf("alert: %d %s", r.Status, r.Body)
	}
	var al struct{ ID string }
	r.JSON(&al)
	ctx := context.Background()
	if err := w.app.App.Background.RunOnce(ctx, "alerts"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`select count(*) from service_events where kind = 'alert.fired' and payload->>'summary' = 'Error Count (5xx) > 0 over 30 min (now 1)'`); n != 1 {
		t.Fatalf("%d alert.fired events", n)
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'alert.fired'`); n != 1 {
		t.Fatalf("%d alert.fired in the outbox", n)
	}
	if err := w.app.App.Background.RunOnce(ctx, "webhook-dispatch"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`select count(*) from mail_outbox where kind = 'alert_fired' and subject = 'Alert fired: API errors'`); n != 4 {
		t.Fatalf("%d alert mails", n)
	}
	if _, err := w.app.Store.Pool.Exec(ctx, `update edge_requests set ts = ts - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	if err := w.app.App.Background.RunOnce(ctx, "alerts"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'alert.resolved'`); n != 1 {
		t.Fatalf("%d alert.resolved", n)
	}
	r = w.dev.Do("PATCH", base+"/alerts/"+al.ID, map[string]any{"enabled": false})
	if r.Status != 200 || !strings.Contains(r.Body, `"state":"disabled"`) {
		t.Fatalf("disable: %d %s", r.Status, r.Body)
	}
	var list struct{ Items []struct{ State string } }
	w.viewer.Do("GET", base+"/alerts", nil).JSON(&list)
	if len(list.Items) != 1 || list.Items[0].State != "disabled" {
		t.Fatalf("%+v", list)
	}
	if r := w.dev.Do("DELETE", base+"/alerts/"+al.ID, nil); r.Status != 204 {
		t.Fatalf("delete: %d", r.Status)
	}
	for i := range 10 {
		alert["name"] = fmt.Sprintf("A%d", i)
		if r := w.dev.Do("POST", base+"/alerts", alert); r.Status != 201 {
			t.Fatalf("alert %d: %d %s", i, r.Status, r.Body)
		}
	}
	if r := w.dev.Do("POST", base+"/alerts", alert); r.Status != 409 || !strings.Contains(r.Body, "Your plan allows 10 alerts.") {
		t.Fatalf("eleventh: %d %s", r.Status, r.Body)
	}
}
