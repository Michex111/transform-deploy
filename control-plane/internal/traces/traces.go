// Package traces is distributed tracing: apps send spans over OTLP/HTTP (protobuf or JSON, optionally gzipped) with a
// token that names their service environment; the control plane keeps them (table spans) and the Traces page lists
// and searches them with the dashboard's grammar (web/src/lib/traces.ts).
package traces

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// ------------------------------------------------------------------------------------------------- tokens

// TokenPrefix starts every ingest token.
const TokenPrefix = "otlp_"

func tokenMAC(key []byte, se uuid.UUID) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("tracing ingest v1:"))
	m.Write(se[:])
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// Token is the ingest token of a service environment: its id and a MAC under the platform's tracing key, so the
// control plane checks it without storing it.
func Token(key []byte, se uuid.UUID) string {
	return TokenPrefix + hex.EncodeToString(se[:]) + tokenMAC(key, se)
}

// ParseToken returns the service environment a valid token is for.
func ParseToken(key []byte, token string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(token, TokenPrefix)
	if !ok || len(rest) != 64 {
		return uuid.Nil, false
	}
	raw, err := hex.DecodeString(rest[:32])
	if err != nil {
		return uuid.Nil, false
	}
	se, err := uuid.FromBytes(raw)
	if err != nil || !hmac.Equal([]byte(rest[32:]), []byte(tokenMAC(key, se))) {
		return uuid.Nil, false
	}
	return se, true
}

// ------------------------------------------------------------------------------------------------- ingest

// Span is one span as kept and as the API answers it.
type Span struct {
	TraceID    string            `json:"trace_id"`
	SpanID     string            `json:"span_id"`
	ParentID   *string           `json:"parent_id"`
	Name       string            `json:"name"`
	Service    string            `json:"service"`
	Kind       string            `json:"kind"`
	Status     string            `json:"status"`
	Start      int64             `json:"start"` // Unix milliseconds
	DurationMS float64           `json:"duration_ms"`
	Attributes map[string]string `json:"attributes"`
}

// Limits on what one request may carry.
const (
	MaxSpansPerRequest = 10_000
	maxAttributes      = 64
	maxKeyLen          = 128
	maxValueLen        = 1024
	maxNameLen         = 256
)

// ErrTooMany is a request with more spans than MaxSpansPerRequest.
var ErrTooMany = errors.New("traces: too many spans in one request")

// Decode reads an OTLP/HTTP export request: protobuf, or JSON (whose ids are hex, as OTLP/JSON says).
func Decode(body []byte, contentType string) (*coltracepb.ExportTraceServiceRequest, error) {
	req := &coltracepb.ExportTraceServiceRequest{}
	if strings.HasPrefix(strings.ToLower(contentType), "application/json") {
		fixed, err := hexIDsToBase64(body)
		if err != nil {
			return nil, err
		}
		return req, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(fixed, req)
	}
	return req, proto.Unmarshal(body, req)
}

// hexIDsToBase64 rewrites the id fields of OTLP/JSON from hex to the base64 protojson expects for bytes.
func hexIDsToBase64(body []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if s, ok := val.(string); ok && (k == "traceId" || k == "spanId" || k == "parentSpanId") {
					if raw, err := hex.DecodeString(s); err == nil {
						x[k] = base64.StdEncoding.EncodeToString(raw)
					}
					continue
				}
				walk(val)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(doc)
	return json.Marshal(doc)
}

func anyString(v *commonpb.AnyValue) string {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue)
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'f', -1, 64)
	case *commonpb.AnyValue_BytesValue:
		return hex.EncodeToString(x.BytesValue)
	case *commonpb.AnyValue_ArrayValue:
		parts := make([]string, 0, len(x.ArrayValue.GetValues()))
		for _, e := range x.ArrayValue.GetValues() {
			parts = append(parts, anyString(e))
		}
		return strings.Join(parts, ",")
	case *commonpb.AnyValue_KvlistValue:
		b, _ := json.Marshal(x.KvlistValue.String())
		return string(b)
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func addAttrs(dst map[string]string, kvs []*commonpb.KeyValue) {
	for _, kv := range kvs {
		if len(dst) >= maxAttributes {
			return
		}
		k := clip(kv.GetKey(), maxKeyLen)
		if k == "" {
			continue
		}
		dst[k] = clip(anyString(kv.GetValue()), maxValueLen)
	}
}

var kinds = map[tracepb.Span_SpanKind]string{
	tracepb.Span_SPAN_KIND_SERVER: "server", tracepb.Span_SPAN_KIND_CLIENT: "client", tracepb.Span_SPAN_KIND_PRODUCER: "producer",
	tracepb.Span_SPAN_KIND_CONSUMER: "consumer", tracepb.Span_SPAN_KIND_INTERNAL: "internal",
}

// Spans turns a request into rows. Spans without valid ids are dropped. The HTTP attributes the Traces page reads
// (http.method, http.route, url.path, http.status_code) are filled from their newer names when only those are sent.
func Spans(req *coltracepb.ExportTraceServiceRequest) ([]Span, error) {
	var out []Span
	for _, rs := range req.GetResourceSpans() {
		resource := map[string]string{}
		addAttrs(resource, rs.GetResource().GetAttributes())
		service := resource["service.name"]
		if service == "" {
			service = "unknown_service"
		}
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				if len(out) >= MaxSpansPerRequest {
					return nil, ErrTooMany
				}
				if len(sp.GetTraceId()) != 16 || len(sp.GetSpanId()) != 8 || allZero(sp.GetTraceId()) || allZero(sp.GetSpanId()) {
					continue
				}
				attrs := map[string]string{}
				addAttrs(attrs, sp.GetAttributes())
				for k, v := range resource {
					if _, ok := attrs[k]; !ok && len(attrs) < maxAttributes {
						attrs[k] = v
					}
				}
				normalizeHTTP(attrs)
				s := Span{
					TraceID: hex.EncodeToString(sp.GetTraceId()), SpanID: hex.EncodeToString(sp.GetSpanId()),
					Name: clip(sp.GetName(), maxNameLen), Service: clip(service, maxNameLen), Kind: kinds[sp.GetKind()], Status: "ok",
					Start: int64(sp.GetStartTimeUnixNano() / 1e6), Attributes: attrs, //nolint:gosec // nanoseconds since 1970 fit
				}
				if s.Kind == "" {
					s.Kind = "internal"
				}
				if p := sp.GetParentSpanId(); len(p) == 8 && !allZero(p) {
					id := hex.EncodeToString(p)
					s.ParentID = &id
				}
				if sp.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR {
					s.Status = "error"
					if m := sp.GetStatus().GetMessage(); m != "" {
						if _, ok := attrs["error.message"]; !ok {
							attrs["error.message"] = clip(m, maxValueLen)
						}
					}
				}
				if end, start := sp.GetEndTimeUnixNano(), sp.GetStartTimeUnixNano(); end > start {
					s.DurationMS = math.Round(float64(end-start)/1e4) / 100
				}
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

func normalizeHTTP(a map[string]string) {
	copyIf := func(to, from string) {
		if _, ok := a[to]; !ok {
			if v, ok := a[from]; ok {
				a[to] = v
			}
		}
	}
	copyIf("http.method", "http.request.method")
	copyIf("http.status_code", "http.response.status_code")
	copyIf("url.path", "http.target")
	if p, ok := a["url.path"]; ok {
		if i := strings.IndexByte(p, '?'); i >= 0 {
			a["url.path"] = p[:i]
		}
	}
}

// ------------------------------------------------------------------------------------------------- search

// Term is one word of the search box.
type Term struct {
	Key, Op, Value string
}

var (
	words   = regexp.MustCompile(`(?:[^\s"]+|"[^"]*")+`)
	keyed   = regexp.MustCompile(`^(\w+)([:<>])(.*)$`)
	number  = regexp.MustCompile(`^\d+(\.\d+)?$`)
	textKey = []string{"span", "route", "path", "service", "method", "kind", "status", "trace"}
)

// SearchError is what is wrong with a search, as a sentence for the person who typed it.
type SearchError string

func (e SearchError) Error() string { return string(e) }

// Parse reads the search box: `service:postgres status:error duration>100 checkout`, or the first thing wrong with it.
func Parse(q string) ([]Term, error) {
	var out []Term
	for _, w := range words.FindAllString(q, -1) {
		m := keyed.FindStringSubmatch(w)
		if m == nil {
			out = append(out, Term{Op: ":", Value: strings.Trim(w, `"`)})
			continue
		}
		key, op, value := m[1], m[2], strings.Trim(m[3], `"`)
		switch {
		case key == "duration":
			if op == ":" || !number.MatchString(value) {
				return nil, SearchError("duration needs > or < and a number of milliseconds, like duration>100.")
			}
		case !slices.Contains(textKey, key):
			return nil, SearchError("“" + key + "” is not something spans can be searched by.")
		case op != ":":
			return nil, SearchError(key + " takes a value after a colon, like " + key + ":value.")
		}
		if value == "" {
			return nil, SearchError(key + " needs a value.")
		}
		out = append(out, Term{Key: key, Op: op, Value: value})
	}
	return out, nil
}

// Root is the facts of a trace's root span a search reads.
type Root struct{ Method, Route, Path string }

// RootOf reads them from a root span.
func RootOf(s Span) Root {
	return Root{Method: s.Attributes["http.method"], Route: s.Attributes["http.route"], Path: s.Attributes["url.path"]}
}

// Match reports whether a span (with its trace's root) satisfies every term.
func Match(s Span, root Root, terms []Term) bool {
	lc := strings.ToLower
	for _, t := range terms {
		v := lc(t.Value)
		ok := false
		switch t.Key {
		case "":
			ok = strings.Contains(lc(s.Name), v) || strings.Contains(lc(root.Route), v) || strings.Contains(lc(root.Path), v)
		case "duration":
			n, _ := strconv.ParseFloat(t.Value, 64)
			ok = (t.Op == ">" && s.DurationMS > n) || (t.Op == "<" && s.DurationMS < n)
		case "span":
			ok = strings.Contains(lc(s.Name), v)
		case "route":
			ok = strings.Contains(lc(root.Route), v)
		case "path":
			ok = strings.Contains(lc(root.Path), v)
		case "service":
			ok = lc(s.Service) == v
		case "method":
			ok = lc(root.Method) == v
		case "kind":
			ok = s.Kind == t.Value
		case "status":
			ok = s.Status == t.Value
		case "trace":
			ok = strings.HasPrefix(s.TraceID, v)
		}
		if !ok {
			return false
		}
	}
	return true
}
