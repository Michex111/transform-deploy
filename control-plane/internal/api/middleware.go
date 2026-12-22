package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/config"
)

// statusWriter records the status and size of a response. Unwrap lets
// http.ResponseController reach the real writer (flushing, deadlines).
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status, w.wrote = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.status, w.wrote = http.StatusOK, true
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Observe wraps h with request ids, panic recovery, security headers, access
// logging and metrics. It logs the matched route and never the query string or
// headers, which can carry codes and tokens.
func Observe(log *slog.Logger, m *Metrics, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-Id")
		if !validRequestID.MatchString(id) {
			id = newRequestID()
		}
		info := &reqInfo{}
		r = r.WithContext(context.WithValue(withRequestID(r.Context(), id), infoKey{}, info))
		w.Header().Set("X-Request-Id", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil && !errors.Is(asError(rec), http.ErrAbortHandler) {
				log.ErrorContext(r.Context(), "panic", "request_id", id, "panic", rec, "stack", string(debug.Stack()))
				if !sw.wrote {
					writeProblem(sw, r, newErr(http.StatusInternalServerError, "internal", "Internal error", "something went wrong"))
				}
			} else if rec != nil {
				panic(rec) // http.ErrAbortHandler must keep propagating
			}
			route := info.route // set by the API layer to the OpenAPI operation id
			if route == "" {
				route = r.Pattern
			}
			if route == "" {
				route = "unmatched"
			}
			attrs := []any{
				"request_id", id, "method", r.Method, "route", route,
				"status", sw.status, "duration_ms", time.Since(start).Milliseconds(), "bytes", sw.bytes,
			}
			if info.userID != "" {
				attrs = append(attrs, "user_id", info.userID, "auth", info.auth)
			}
			log.InfoContext(r.Context(), "request", attrs...)
			if m != nil {
				m.observe(r.Method, route, sw.status, time.Since(start))
			}
		}()
		h.ServeHTTP(sw, r)
	})
}

func asError(v any) error {
	if err, ok := v.(error); ok {
		return err
	}
	return nil
}

// LimitBody caps request bodies at max; a larger body is refused with 413.
func LimitBody(max int64, h http.Handler) http.Handler {
	return LimitBodyBy(func(*http.Request) int64 { return max }, h)
}

// LimitBodyBy is LimitBody with a limit chosen per request (webhooks need more room than the API).
func LimitBodyBy(limit func(*http.Request) int64, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		max := limit(r)
		if r.ContentLength > max {
			writeProblem(w, r, newErr(http.StatusRequestEntityTooLarge, "body_too_large", "Request too large", "the request body is too large"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, max)
		h.ServeHTTP(w, r)
	})
}

// Authenticate resolves the caller before the request reaches the API handlers.
// Every route it wraps requires authentication. rates (may be nil) slows down clients whose
// credentials keep failing: past the limit they are refused before the credentials are looked at.
func Authenticate(a *auth.Authenticator, cfg *config.Config, log *slog.Logger, rates *Rates, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if blocked, retry := rates.authBlocked(r); blocked {
			rates.count(classAuthFail)
			writeProblem(w, r, tooMany(retry))
			return
		}
		p, err := a.Authenticate(r)
		switch {
		case err == nil:
		case errors.Is(err, auth.ErrNoCredentials):
			writeProblem(w, r, errUnauthorized("authentication is required"))
			return
		case errors.Is(err, auth.ErrBadCredentials):
			rates.authFailed(r)
			// The reason stays in the log: telling a client why a token failed helps forgers.
			log.InfoContext(r.Context(), "authentication failed", "request_id", RequestID(r.Context()), "reason", err.Error())
			writeProblem(w, r, errUnauthorized("the credentials are invalid or expired"))
			return
		case errors.Is(err, auth.ErrAccountDisabled):
			writeProblem(w, r, errForbidden("account_disabled", "this account is disabled"))
			return
		case errors.Is(err, auth.ErrIntrospectionUnavailable):
			log.ErrorContext(r.Context(), "api key check unavailable", "request_id", RequestID(r.Context()), "err", err)
			writeProblem(w, r, errUnavailable("could not check the API key right now, try again shortly"))
			return
		default:
			log.ErrorContext(r.Context(), "authentication error", "request_id", RequestID(r.Context()), "err", err)
			writeProblem(w, r, errUnavailable("authentication is temporarily unavailable"))
			return
		}

		if p.Method == auth.MethodSession && !safeMethod(r.Method) {
			if e := checkCSRF(cfg, p, r); e != nil {
				writeProblem(w, r, e)
				return
			}
		}
		setActor(r.Context(), p)
		h.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// ownOrigin reports whether a request came from our own pages. The configured public address is one way to
// reach them; a local alias or a forwarded port (localhost for 127.0.0.1) is another, and there the browser
// says so itself: Sec-Fetch-Site is set by the browser, and no page can forge it.
func ownOrigin(cfg *config.Config, r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "" || o == cfg.Origin() || r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// checkCSRF protects cookie-authenticated unsafe requests two ways: a browser-sent
// Origin, when present, must be ours (see ownOrigin), and the per-session token must be echoed.
func checkCSRF(cfg *config.Config, p *auth.Principal, r *http.Request) *Error {
	if !ownOrigin(cfg, r) {
		return errForbidden("csrf_origin", "cross-origin request refused")
	}
	if !auth.CheckCSRF(p.CSRF, r.Header.Get(cfg.CSRFHeaderName)) {
		return errForbidden("csrf_token", "missing or invalid "+cfg.CSRFHeaderName+" header; read it from GET /api/v1/me")
	}
	return nil
}

// reqInfo is filled in by inner layers (which see derived requests) so the
// outermost logger can report the matched operation and the caller.
type reqInfo struct {
	route  string
	userID string
	auth   string
}

type infoKey struct{}

func info(ctx context.Context) *reqInfo {
	i, _ := ctx.Value(infoKey{}).(*reqInfo)
	if i == nil {
		return &reqInfo{} // outside Observe (tests of inner layers): record into the void
	}
	return i
}

// setRoute names the matched operation for logs and metrics. Called from the
// strict-handler middleware, so the name is an OpenAPI operationId: a bounded set.
func setRoute(ctx context.Context, name string) { info(ctx).route = name }

func setActor(ctx context.Context, p *auth.Principal) {
	i := info(ctx)
	i.userID, i.auth = p.UserID.String(), string(p.Method)
}
