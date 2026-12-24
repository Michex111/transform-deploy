package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/traces"
)

// Distributed traces: where an app sends spans and with which token, the OTLP/HTTP ingest (POST /otlp/v1/traces),
// and the Traces page's list and trace view.

const (
	// OTLPPath is where apps send spans.
	OTLPPath = "/otlp/v1/traces"
	// MaxOTLPBody is how many bytes one export may take on the wire; maxOTLPExpanded once decompressed.
	MaxOTLPBody     = 8 << 20
	maxOTLPExpanded = 32 << 20
	// traceScan is how many of a window's newest spans the list reads before filtering.
	traceScan = 20_000
)

// randomKey is 32 random bytes for a platform key.
func randomKey() []byte { return protection.NewLinkKey() }

// tracingKey is the platform's key that ingest tokens are made with.
func (s *Server) tracingKey(ctx context.Context) ([]byte, error) {
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if len(s.traceKey) > 0 {
		return s.traceKey, nil
	}
	key, err := s.Store.EnsurePlatformKey(ctx, db.EnsurePlatformKeyParams{Name: "tracing", Key: randomKey()})
	if err != nil {
		return nil, err
	}
	s.traceKey = key
	return key, nil
}

func (s *Server) GetTracingConfig(ctx context.Context, req apigen.GetTracingConfigRequestObject) (apigen.GetTracingConfigResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	key, err := s.tracingKey(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := s.Cfg.OTLPEndpoint
	if endpoint == "" {
		endpoint = s.Cfg.Origin() + OTLPPath
	}
	return apigen.GetTracingConfig200JSONResponse{Endpoint: endpoint, Protocol: "http/protobuf", Token: traces.Token(key, env.ID)}, nil
}

// IngestTraces is POST /otlp/v1/traces: an OTLP/HTTP trace export, protobuf or JSON, optionally gzipped, with the
// service environment's token as a bearer token.
func (s *Server) IngestTraces(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if blocked, retry := s.Rates.authBlocked(r); blocked {
		writeProblem(w, r, tooMany(retry))
		return
	}
	key, err := s.tracingKey(ctx)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	se, ok := traces.ParseToken(key, strings.TrimSpace(token))
	if !ok {
		s.Rates.authFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	orgs, err := s.serviceEnvOrgs(r, []uuid.UUID{se})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	org, known := orgs[se]
	if !known {
		http.Error(w, "unknown service environment", http.StatusNotFound)
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, MaxOTLPBody)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		defer func() { _ = zr.Close() }()
		body = io.LimitReader(zr, maxOTLPExpanded)
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ct := r.Header.Get("Content-Type")
	req, err := traces.Decode(raw, ct)
	if err != nil {
		http.Error(w, "the body is not an OTLP trace export", http.StatusBadRequest)
		return
	}
	spans, err := traces.Spans(req)
	if err != nil {
		http.Error(w, "too many spans in one request", http.StatusRequestEntityTooLarge)
		return
	}
	if err := s.storeSpans(ctx, org, se, spans); err != nil {
		s.Log.ErrorContext(ctx, "traces: store", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	// An empty ExportTraceServiceResponse in the request's encoding.
	if strings.HasPrefix(strings.ToLower(ct), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) storeSpans(ctx context.Context, org, se uuid.UUID, spans []traces.Span) error {
	if len(spans) == 0 {
		return nil
	}
	n := len(spans)
	tids, sids, names, services, kinds, statuses, attrs := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	parents := make([]*string, n)
	starts := make([]int64, n)
	durs := make([]float64, n)
	for i, sp := range spans {
		tids[i], sids[i], parents[i], names[i], services[i], kinds[i], statuses[i] = sp.TraceID, sp.SpanID, sp.ParentID, sp.Name, sp.Service, sp.Kind, sp.Status
		starts[i], durs[i] = sp.Start, sp.DurationMS
		b, err := json.Marshal(sp.Attributes)
		if err != nil {
			return err
		}
		attrs[i] = string(b)
	}
	_, err := s.Store.Pool.Exec(ctx, `insert into spans (org_id, service_env_id, trace_id, span_id, parent_id, name, service, kind, status, start_ms, duration_ms, attributes)
		select $1, $2, t, sp, p, nm, sv, k, st, s, d, a::jsonb
		from unnest($3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[], $10::bigint[], $11::float8[], $12::text[]) as x(t, sp, p, nm, sv, k, st, s, d, a)
		on conflict do nothing`, org, se, tids, sids, parents, names, services, kinds, statuses, starts, durs, attrs)
	return err
}

func spanOf(r db.Span) traces.Span {
	s := traces.Span{TraceID: r.TraceID, SpanID: r.SpanID, ParentID: r.ParentID, Name: r.Name, Service: r.Service, Kind: r.Kind,
		Status: r.Status, Start: r.StartMs, DurationMS: r.DurationMs, Attributes: map[string]string{}}
	_ = json.Unmarshal(r.Attributes, &s.Attributes)
	return s
}

func apiSpan(s traces.Span) apigen.Span {
	return apigen.Span{TraceId: s.TraceID, SpanId: s.SpanID, ParentId: s.ParentID, Name: s.Name, Service: s.Service,
		Kind: apigen.SpanKind(s.Kind), Status: apigen.SpanStatus(s.Status), Start: s.Start, DurationMs: s.DurationMS, Attributes: s.Attributes}
}

func splitCSV(p *string) []string {
	if p == nil {
		return nil
	}
	var out []string
	for _, v := range strings.Split(*p, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) ListTraces(ctx context.Context, req apigen.ListTracesRequestObject) (apigen.ListTracesResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p := req.Params
	to := time.Now()
	if p.To != nil {
		to = time.Unix(*p.To, 0)
	}
	from := to.Add(-time.Hour)
	if p.From != nil {
		from = time.Unix(*p.From, 0)
	}
	if !to.After(from) {
		return nil, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	list := "spans"
	if p.List != nil && *p.List == "traces" {
		list = "traces"
	}
	q := ""
	if p.Q != nil {
		q = *p.Q
	}
	terms, err := traces.Parse(q)
	if err != nil {
		return nil, titled(errBadRequest("bad_search", err.Error()), "Bad search")
	}
	limit := 100
	if p.Limit != nil {
		limit = min(max(*p.Limit, 1), 200)
	}
	want := map[string][]string{"status": splitCSV(p.Status), "kind": splitCSV(p.Kind), "service": splitCSV(p.Service), "span": splitCSV(p.Span),
		"method": splitCSV(p.Method), "route": splitCSV(p.Route), "path": splitCSV(p.Path)}
	pass := func(k, v string) bool { return len(want[k]) == 0 || slices.Contains(want[k], v) }

	rows, err := s.Store.RecentSpans(ctx, db.RecentSpansParams{ServiceEnvID: env.ID, StartMs: from.UnixMilli(), StartMs_2: to.UnixMilli(), Limit: traceScan})
	if err != nil {
		return nil, err
	}
	spans := make([]traces.Span, 0, len(rows))
	byTrace := map[string][]traces.Span{}
	var ids []string
	for _, r := range rows {
		sp := spanOf(r)
		spans = append(spans, sp)
		if _, ok := byTrace[sp.TraceID]; !ok {
			ids = append(ids, sp.TraceID)
		}
		byTrace[sp.TraceID] = append(byTrace[sp.TraceID], sp)
	}
	roots := map[string]traces.Span{}
	if len(ids) > 0 {
		rr, err := s.Store.TraceRoots(ctx, db.TraceRootsParams{ServiceEnvID: env.ID, TraceIds: ids})
		if err != nil {
			return nil, err
		}
		for _, r := range rr {
			roots[r.TraceID] = spanOf(r)
		}
	}
	facets := apigen.TraceFacets{Status: map[string]int{}, Kind: map[string]int{}, Service: map[string]int{}, Span: map[string]int{},
		Method: map[string]int{}, Route: map[string]int{}, Path: map[string]int{}}
	out := apigen.TraceList{List: apigen.TraceListList(list), Items: []apigen.TraceList_Items_Item{}}
	total := 0
	if list == "traces" {
		type row struct {
			start int64
			v     apigen.TraceRow
		}
		var picked []row
		for _, id := range ids {
			root := roots[id]
			rf := traces.RootOf(root)
			hit := false
			errored := false
			for _, sp := range byTrace[id] {
				if traces.Match(sp, rf, terms) {
					hit = true
				}
				errored = errored || sp.Status == "error"
			}
			if root.Status == "error" {
				errored = true
			}
			if !hit {
				continue
			}
			status := "ok"
			if errored {
				status = "error"
			}
			facets.Status[status]++
			facets.Method[rf.Method]++
			facets.Route[rf.Route]++
			facets.Path[rf.Path]++
			if !pass("status", status) || !pass("method", rf.Method) || !pass("route", rf.Route) || !pass("path", rf.Path) {
				continue
			}
			total++
			code, _ := strconv.Atoi(root.Attributes["http.status_code"])
			count, err := s.traceSpanCount(ctx, env.ID, id, len(byTrace[id]))
			if err != nil {
				return nil, err
			}
			picked = append(picked, row{start: root.Start, v: apigen.TraceRow{TraceId: id, Start: root.Start, Method: rf.Method, Route: rf.Route, Path: rf.Path,
				StatusCode: code, DurationMs: root.DurationMS, SpanCount: count, Error: errored}})
		}
		slices.SortFunc(picked, func(a, b row) int { return int(b.start - a.start) })
		for _, r := range picked[:min(len(picked), limit)] {
			var it apigen.TraceList_Items_Item
			if err := it.FromTraceRow(r.v); err != nil {
				return nil, err
			}
			out.Items = append(out.Items, it)
		}
	} else {
		for _, sp := range spans {
			rf := traces.RootOf(roots[sp.TraceID])
			if !traces.Match(sp, rf, terms) {
				continue
			}
			facets.Status[sp.Status]++
			facets.Kind[sp.Kind]++
			facets.Service[sp.Service]++
			facets.Span[sp.Name]++
			if !pass("status", sp.Status) || !pass("kind", sp.Kind) || !pass("service", sp.Service) || !pass("span", sp.Name) {
				continue
			}
			total++
			if len(out.Items) < limit {
				var it apigen.TraceList_Items_Item
				if err := it.FromSpan(apiSpan(sp)); err != nil {
					return nil, err
				}
				out.Items = append(out.Items, it)
			}
		}
	}
	out.Total, out.Facets = total, facets
	return apigen.ListTraces200JSONResponse(out), nil
}

// traceSpanCount is how many spans a trace has (those seen in the window, or all when it may have more).
func (s *Server) traceSpanCount(ctx context.Context, se uuid.UUID, id string, seen int) (int, error) {
	if seen < 50 {
		rows, err := s.Store.TraceSpans(ctx, db.TraceSpansParams{ServiceEnvID: se, TraceID: id})
		if err != nil {
			return 0, err
		}
		return max(len(rows), seen), nil
	}
	return seen, nil
}

func (s *Server) GetTrace(ctx context.Context, req apigen.GetTraceRequestObject) (apigen.GetTraceResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("trace_not_found", "There is no trace with that id in this service environment."), "Trace not found")
	id := strings.ToLower(req.TraceId)
	if len(id) != 32 {
		return nil, notFound
	}
	rows, err := s.Store.TraceSpans(ctx, db.TraceSpansParams{ServiceEnvID: env.ID, TraceID: id})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFound
	}
	out := apigen.Trace{TraceId: id, Spans: make([]apigen.Span, 0, len(rows))}
	for _, r := range rows {
		out.Spans = append(out.Spans, apiSpan(spanOf(r)))
	}
	return apigen.GetTrace200JSONResponse(out), nil
}

// RegisterTraceTasks adds the spans' retention.
func (s *Server) RegisterTraceTasks(r *background.Runner) {
	r.Add(background.Task{Name: "spans-prune", Every: time.Hour, Run: func(ctx context.Context) error {
		_, err := s.Store.PruneSpans(ctx)
		return err
	}})
}
