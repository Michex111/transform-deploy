// Package api is the REST API: handlers for the OpenAPI spec in api/openapi.yaml,
// the middleware around them, and RFC 9457 problem responses.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"

	"transform-deploy/control-plane/internal/entitlements"
)

// FieldError points at one invalid input.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Error is an error the client is allowed to see. Handlers return it; anything
// else becomes an opaque 500.
type Error struct {
	Status  int
	Code    string // stable, machine-readable
	Title   string
	Detail  string
	Fields  []FieldError
	Headers map[string]string
	// Feature and RequiredPlan are set on 402 plan_required.
	Feature      string
	RequiredPlan string
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

func newErr(status int, code, title, detail string) *Error {
	return &Error{Status: status, Code: code, Title: title, Detail: detail}
}

// Constructors for the errors handlers use.
func errBadRequest(code, detail string) *Error {
	return newErr(http.StatusBadRequest, code, "Bad request", detail)
}
func errUnauthorized(detail string) *Error {
	e := newErr(http.StatusUnauthorized, "unauthenticated", "Authentication required", detail)
	e.Headers = map[string]string{"WWW-Authenticate": `Bearer realm="transform"`}
	return e
}
func errForbidden(code, detail string) *Error {
	return newErr(http.StatusForbidden, code, "Forbidden", detail)
}
func errNotFound(code, detail string) *Error {
	return newErr(http.StatusNotFound, code, "Not found", detail)
}
func errConflict(code, detail string) *Error {
	return newErr(http.StatusConflict, code, "Conflict", detail)
}
func errUnavailable(detail string) *Error {
	return newErr(http.StatusServiceUnavailable, "unavailable", "Service unavailable", detail)
}

// errPlanRequired is 402: the organization's plan does not include what was asked for.
func errPlanRequired(re *entitlements.RequiredError) *Error {
	detail := re.Detail
	if re.Required != "" {
		detail += "; the " + re.Required + " plan includes it"
	}
	e := newErr(http.StatusPaymentRequired, "plan_required", "Plan upgrade required", detail)
	e.Feature, e.RequiredPlan = re.What, re.Required
	return e
}

type problemBody struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    string       `json:"detail,omitempty"`
	Code      string       `json:"code,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
	// plan_required only.
	Feature      string `json:"feature,omitempty"`
	RequiredPlan string `json:"required_plan,omitempty"`
}

func writeProblem(w http.ResponseWriter, r *http.Request, e *Error) {
	for k, v := range e.Headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(problemBody{
		Type: "about:blank", Title: e.Title, Status: e.Status, Detail: e.Detail,
		Code: e.Code, RequestID: RequestID(r.Context()), Errors: e.Fields,
		Feature: e.Feature, RequiredPlan: e.RequiredPlan,
	})
}

type requestIDKey struct{}

// RequestID returns the id of the request in ctx ("" outside a request).
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

func newRequestID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// errNotImplemented answers an operation of the contract that this server does not serve yet.
func errNotImplemented(operation string) *Error {
	return newErr(http.StatusNotImplemented, "not_implemented", "Not implemented",
		"this control plane does not serve "+operation+" yet")
}
