package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"transform-deploy/control-plane/tests/support"
)

// An app sends spans with the OpenTelemetry SDK to the endpoint and token the tracing config gives; the Traces page
// lists spans and traces, searches them, counts facets and shows one trace.
func TestTracesAreIngestedOverOTLPAndSearched(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s", se)
	var cfg struct{ Endpoint, Protocol, Token string }
	r := w.viewer.Do("GET", base+"/tracing/config", nil)
	r.JSON(&cfg)
	if r.Status != 200 || cfg.Protocol != "http/protobuf" || !strings.HasPrefix(cfg.Token, "otlp_") || cfg.Endpoint != w.app.URL+"/otlp/v1/traces" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	ctx := context.Background()
	exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(cfg.Endpoint), otlptracehttp.WithHeaders(map[string]string{"Authorization": "Bearer " + cfg.Token}),
		otlptracehttp.WithCompression(otlptracehttp.GzipCompression))
	if err != nil {
		t.Fatal(err)
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp), sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "api"))))
	tr := tp.Tracer("test")
	for i, route := range []string{"/v1/orders", "/v1/orders/:id"} {
		rctx, root := tr.Start(ctx, "GET "+route, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(
			attribute.String("http.request.method", "GET"), attribute.String("http.route", route), attribute.String("url.path", strings.Replace(route, ":id", "42", 1)),
			attribute.Int("http.response.status_code", 200)))
		_, db := tr.Start(rctx, "SELECT orders", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attribute.String("db.system", "postgresql")))
		time.Sleep(3 * time.Millisecond)
		if i == 1 {
			db.SetStatus(codes.Error, "query timed out")
		}
		db.End()
		root.End()
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatalf("export: %v", err)
	}

	type list struct {
		List   string
		Total  int
		Items  []map[string]any
		Facets map[string]map[string]int
	}
	var l list
	w.viewer.Do("GET", base+"/traces", nil).JSON(&l)
	if l.List != "spans" || l.Total != 4 || l.Facets["kind"]["client"] != 2 || l.Facets["status"]["error"] != 1 || l.Facets["service"]["api"] != 4 {
		t.Fatalf("spans: %+v", l)
	}
	w.viewer.Do("GET", base+"/traces?q="+urlq("status:error duration>1")+"&kind=client", nil).JSON(&l)
	if l.Total != 1 || l.Items[0]["name"] != "SELECT orders" || l.Items[0]["attributes"].(map[string]any)["error.message"] != "query timed out" {
		t.Fatalf("search: %+v", l)
	}
	w.viewer.Do("GET", base+"/traces?list=traces&route="+urlq("/v1/orders/:id"), nil).JSON(&l)
	if l.Total != 1 || l.Items[0]["error"] != true || l.Items[0]["span_count"] != float64(2) || l.Items[0]["method"] != "GET" ||
		l.Items[0]["path"] != "/v1/orders/42" || l.Items[0]["status_code"] != float64(200) || l.Facets["route"]["/v1/orders"] != 1 {
		t.Fatalf("traces: %+v", l)
	}
	if r := w.viewer.Do("GET", base+"/traces?q="+urlq("color:red"), nil); r.Status != 400 || !strings.Contains(r.Body, "is not something spans can be searched by") {
		t.Fatalf("bad search: %d %s", r.Status, r.Body)
	}
	id := l.Items[0]["trace_id"].(string)
	var one struct {
		TraceID string `json:"trace_id"`
		Spans   []struct {
			Name     string
			ParentID *string `json:"parent_id"`
		}
	}
	r = w.viewer.Do("GET", base+"/traces/"+id, nil)
	r.JSON(&one)
	if r.Status != 200 || len(one.Spans) != 2 || one.Spans[0].ParentID != nil || one.Spans[1].ParentID == nil {
		t.Fatalf("trace: %d %s", r.Status, r.Body)
	}
	if r := w.otherOwner.Do("GET", fmt.Sprintf("/api/v1/orgs/bravo/service-envs/%s/traces/%s", se, id), nil); r.Status != 404 {
		t.Fatalf("another team: %d", r.Status)
	}

	// OTLP/JSON with hex ids works too; a wrong token does not.
	tid, sid := strings.Repeat("ab", 16), strings.Repeat("cd", 8)
	now := time.Now().UnixNano()
	body := fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"worker"}}]},
		"scopeSpans":[{"spans":[{"traceId":%q,"spanId":%q,"name":"job","kind":1,"startTimeUnixNano":"%d","endTimeUnixNano":"%d"}]}]}]}`, tid, sid, now, now+5e6)
	if r := w.app.Anonymous("POST", "/otlp/v1/traces", body, "Content-Type", "application/json", "Authorization", "Bearer otlp_"+strings.Repeat("0", 64)); r.Status != 401 {
		t.Fatalf("bad token: %d", r.Status)
	}
	if r := w.app.Anonymous("POST", "/otlp/v1/traces", body, "Content-Type", "application/json", "Authorization", "Bearer "+cfg.Token); r.Status != 200 {
		t.Fatalf("json: %d %s", r.Status, r.Body)
	}
	r = w.viewer.Do("GET", base+"/traces/"+tid, nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"service":"worker"`) || !strings.Contains(r.Body, `"kind":"internal"`) || !strings.Contains(r.Body, `"duration_ms":5`) {
		t.Fatalf("json trace: %d %s", r.Status, r.Body)
	}
}

func urlq(s string) string {
	return strings.NewReplacer(" ", "%20", ":", "%3A", ">", "%3E", "/", "%2F").Replace(s)
}
