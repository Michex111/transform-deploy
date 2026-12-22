package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"sync"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	oapimw "github.com/oapi-codegen/nethttp-middleware"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/billing"
	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/metricstore"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/sandbox"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// Server implements apigen.StrictServerInterface.
type Server struct {
	Cfg      *config.Config
	Store    *store.Store
	Sessions *auth.Sessions
	Log      *slog.Logger
	// GitHub and Jobs are nil when the GitHub integration is not configured.
	GitHub gitprovider.Provider
	Jobs   Resolver
	// Gateway is nil when the agent gateway is not configured.
	Gateway *agentgw.Gateway
	// Sandboxes runs sandboxes; nil when the agent gateway is not configured.
	Sandboxes sandbox.Runtime
	// Blob holds archived build logs; nil when no object storage is configured.
	Blob blob.Store
	// Background runs the platform areas' periodic tasks; handlers register theirs at start-up.
	Background *background.Runner
	// RequestLog is what the edge routers served, one record per request.
	RequestLog *requestlog.Store
	// Vault seals environment variables; nil when CP_SECRETS_KEYS is not set.
	Vault *secrets.Vault
	// Deploys plans deployments; nil unless GitHub, the gateway and the queue are configured.
	Deploys *deploy.Deployer
	// TXT checks domain ownership; nil uses the system resolver.
	TXT TXTResolver
	// Plans answers what an organization's plan allows; nil reads plans from the store.
	Plans entitlements.Checker
	// Instances is the catalog of instance types; nil means the built-in one.
	Instances *compute.Catalog
	// Rates limits request rates by class; nil limits nothing.
	Rates *Rates
	// Events wakes live event streams; nil makes them poll.
	Events *events.Bus
	// Metrics are the process metrics; nil counts nothing.
	Metrics *Metrics
	// MetricStore holds what services use and serve; nil means metrics cannot be read.
	MetricStore *metricstore.Store
	// Logs holds the lines containers wrote; nil means only live logs can be read.
	Logs *logstore.Store
	// Billing applies plan changes; nil means billing.Manual.
	Billing billing.Provider
	// Identity and Verifier serve the dashboard's own sign-in pages; nil means those answer 503.
	Identity *auth.Identity
	Verifier *auth.Verifier
	// WebhookClient sends webhook deliveries; nil builds one from Cfg.Webhooks.
	WebhookClient *http.Client

	protMu   sync.Mutex
	protKeys protection.Keys // the keys shared with the routers (protectionKeys)
	traceKey []byte          // the key ingest tokens are made with (tracingKey)
}

// plans returns the entitlement checker.
func (s *Server) plans() entitlements.Checker {
	if s.Plans != nil {
		return s.Plans
	}
	return entitlements.New(entitlements.StoreSource{Q: s.Store.Queries})
}

func (s *Server) instances() *compute.Catalog {
	if s.Instances != nil {
		return s.Instances
	}
	return compute.Default()
}

func (s *Server) billing() billing.Provider {
	if s.Billing != nil {
		return s.Billing
	}
	return billing.Manual{}
}

func (s *Server) webhookClient() *http.Client {
	if s.WebhookClient != nil {
		return s.WebhookClient
	}
	w := s.Cfg.Webhooks
	return webhooks.NewClient(webhooks.ClientConfig{Timeout: w.Timeout, AllowPrivate: w.AllowPrivate, RootCAs: w.RootCAs})
}

var _ apigen.StrictServerInterface = (*Server)(nil)

// Handler returns the /api/v1 handler: request validation against the OpenAPI
// document, then the strict handlers. Authentication is applied by the caller
// (see Authenticate) so it runs before validation.
func (s *Server) Handler() (http.Handler, error) {
	spec, err := apigen.GetSwagger()
	if err != nil {
		return nil, err
	}
	validatorWith := func(excludeBody bool) func(http.Handler) http.Handler {
		return oapimw.OapiRequestValidatorWithOptions(spec, &oapimw.Options{
			SilenceServersWarning: true,
			Options: openapi3filter.Options{
				// Authentication already happened in middleware; the spec's security
				// schemes are documentation for clients.
				AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
				ExcludeRequestBody: excludeBody,
			},
			ErrorHandlerWithOpts: func(_ context.Context, err error, w http.ResponseWriter, r *http.Request, _ oapimw.ErrorHandlerOpts) {
				writeProblem(w, r, validationError(err))
			},
		})
	}
	checked, unbuffered := validatorWith(false), validatorWith(true)
	// A file uploaded to a blob store is any bytes: the validator would read all of it into memory to check that it is
	// "a string", so its body is streamed to the handler unchecked (the path and query still are).
	validator := func(next http.Handler) http.Handler {
		all, files := checked(next), unbuffered(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if IsBlobFileUpload(r) {
				files.ServeHTTP(w, r)
				return
			}
			all.ServeHTTP(w, r)
		})
	}
	name := func(next apigen.StrictHandlerFunc, operationID string) apigen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			setRoute(ctx, operationID)
			if err := s.Rates.takeHeavy(ctx, operationID); err != nil {
				return nil, err
			}
			// Streaming handlers need the request (for Accept and Last-Event-ID); sign-in sets a cookie.
			ctx = context.WithValue(context.WithValue(ctx, requestKey{}, r), writerKey{}, w)
			return next(ctx, w, r, req)
		}
	}
	strict := apigen.NewStrictHandlerWithOptions(s, []apigen.StrictMiddlewareFunc{name}, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeProblem(w, r, errBadRequest("invalid_request", "the request could not be read"))
		},
		ResponseErrorHandlerFunc: s.WriteError,
	})
	return validator(apigen.HandlerWithOptions(strict, apigen.StdHTTPServerOptions{
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeProblem(w, r, errBadRequest("invalid_request", "the request is malformed"))
		},
	})), nil
}

// WriteError answers a request whose handler returned err: the client-visible errors
// become their problem+json, a plan refusal becomes 402, and anything else is an opaque 500.
func (s *Server) WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *Error
	if errors.As(err, &ae) {
		writeProblem(w, r, ae)
		return
	}
	if re, ok := entitlements.IsRequired(err); ok {
		writeProblem(w, r, errPlanRequired(re))
		return
	}
	s.Log.ErrorContext(r.Context(), "handler error", "request_id", RequestID(r.Context()), "err", err)
	writeProblem(w, r, newErr(http.StatusInternalServerError, "internal", "Internal error", "something went wrong"))
}

// validationError turns the OpenAPI validator's error into a problem. Messages
// from the validator describe the request's own shape, so they are safe to show.
func validationError(err error) *Error {
	var re *routers.RouteError
	if errors.As(err, &re) {
		if re.Reason == routers.ErrMethodNotAllowed.Error() {
			return newErr(http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", "this method is not supported here")
		}
		return errNotFound("route_not_found", "no such endpoint")
	}
	var re2 *openapi3filter.RequestError
	if errors.As(err, &re2) {
		e := errBadRequest("invalid_request", "the request does not match the API schema")
		e.Fields = []FieldError{{Field: requestField(re2), Message: re2.Reason}}
		return e
	}
	return errBadRequest("invalid_request", "the request does not match the API schema")
}

func requestField(e *openapi3filter.RequestError) string {
	switch {
	case e.Parameter != nil:
		return e.Parameter.In + "." + e.Parameter.Name
	case e.RequestBody != nil:
		return "body"
	}
	return ""
}

// principal returns the authenticated caller. Authenticate guarantees one exists.
func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil, errUnauthorized("authentication is required")
	}
	return p, nil
}

// orgAccess is the result of checking that the caller may act in an organization.
type orgAccess struct {
	Org  db.Org
	Role auth.Role
	P    *auth.Principal
}

// requireOrg finds the organization by slug and checks the caller's role.
//
// A missing organization and an organization the caller is not in produce the
// identical 404, so slugs cannot be probed. A member without enough rights gets 403.
func (s *Server) requireOrg(ctx context.Context, slug string, min auth.Role) (*orgAccess, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	notFound := errNotFound("org_not_found", "no such organization")
	org, err := s.Store.GetOrgBySlug(ctx, slug)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, notFound
		}
		return nil, err
	}
	// A personal access token scoped to one organization sees no other, as if it did not exist.
	if !p.InScope(org.ID) {
		return nil, notFound
	}
	// The team can end every token made before a moment (Security settings).
	if p.PersonalToken && org.TokensRevokedAt != nil && !p.TokenCreatedAt.After(*org.TokensRevokedAt) {
		return nil, errForbidden("token_revoked", "this organization revoked access tokens made before "+org.TokensRevokedAt.UTC().Format("2006-01-02 15:04")+" UTC; make a new one")
	}
	role, err := s.Store.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: org.ID, UserID: p.UserID})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, notFound
		}
		return nil, err
	}
	if !auth.Role(role).AtLeast(min) {
		return nil, errForbidden("insufficient_role", "this needs the "+string(min)+" role or higher")
	}
	if org.SuspendedAt != nil && !isRead(ctx) {
		// A suspended organization can be looked at but not changed or started: its members may still read what
		// they have, platform administrators (who lift the suspension) may do anything.
		admin, err := s.Store.IsPlatformAdmin(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		if !admin {
			return nil, errOrgSuspended(org.SuspendedReason)
		}
	}
	return &orgAccess{Org: org, Role: auth.Role(role), P: p}, nil
}

// isRead reports whether the request being served only reads. A request that cannot be told (a handler that
// is not behind the API's handler chain, such as the shell socket) counts as a write.
func isRead(ctx context.Context) bool {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	return r != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

// errOrgSuspended is the refusal for a suspended organization. It says why, because the organization's own
// people are the ones who must act on it.
func errOrgSuspended(reason *string) *Error {
	msg := "this organization is suspended: nothing in it can be changed or started"
	if reason != nil && *reason != "" {
		msg += " (reason: " + *reason + ")"
	}
	return errForbidden("org_suspended", msg+". Contact the platform operator.")
}

// audit records an action in the organization's log. Call it inside the same
// transaction as the change. Metadata must never contain secrets or addresses.
func (s *Server) audit(ctx context.Context, q *db.Queries, org uuid.UUID, p *auth.Principal, action, targetKind, targetID string, meta map[string]any) error {
	if meta == nil {
		meta = map[string]any{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	kind := "user"
	if p.Method == auth.MethodAPIKey {
		kind = "api_key"
		meta["api_key_id"] = p.KeyID
		if raw, err = json.Marshal(meta); err != nil {
			return err
		}
	}
	actor := p.UserID
	return q.InsertAudit(ctx, db.InsertAuditParams{
		OrgID:       uuid.NullUUID{UUID: org, Valid: org != uuid.Nil}, // platform actions have no organization
		ActorUserID: uuid.NullUUID{UUID: actor, Valid: true},
		ActorKind:   kind, Action: action, TargetKind: targetKind, TargetID: targetID, Metadata: raw,
	})
}

// auditSystem writes an audit entry for something the platform did by itself (a sandbox that expired, an alert that
// fired, a service put to sleep): no person is the actor.
func (s *Server) auditSystem(ctx context.Context, q *db.Queries, org uuid.UUID, action, targetKind, targetID string, meta map[string]any) error {
	if meta == nil {
		meta = map[string]any{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return q.InsertAudit(ctx, db.InsertAuditParams{
		OrgID:     uuid.NullUUID{UUID: org, Valid: org != uuid.Nil},
		ActorKind: "system", Action: action, TargetKind: targetKind, TargetID: targetID, Metadata: raw,
	})
}

// isUniqueViolation reports a Postgres unique_violation (23505), optionally on one constraint.
func isUniqueViolation(err error, constraint string) bool {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "23505" {
		return false
	}
	return constraint == "" || pe.ConstraintName == constraint
}

var reBlobFileUpload = regexp.MustCompile(`^/api/v1/orgs/[^/]+/stores/[^/]+/blobs$`)

// IsBlobFileUpload is a file sent to a blob store through the API (putBlob's application/octet-stream form): its body
// may be as large as a blob, and is streamed to storage.
func IsBlobFileUpload(r *http.Request) bool {
	if r.Method != http.MethodPut || !reBlobFileUpload.MatchString(r.URL.Path) {
		return false
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return ct == "application/octet-stream"
}
