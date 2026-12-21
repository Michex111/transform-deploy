package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

var (
	// ErrNoCredentials: the request presented nothing.
	ErrNoCredentials = errors.New("no credentials")
	// ErrBadCredentials: something was presented and it was wrong, expired or revoked.
	ErrBadCredentials = errors.New("bad credentials")
	// ErrAccountDisabled: valid credentials for a disabled account.
	ErrAccountDisabled = errors.New("account disabled")
)

// Authenticator resolves the caller of a request.
type Authenticator struct {
	Store         *store.Store
	Verifier      *Verifier
	Introspector  *Introspector
	Sessions      *Sessions
	RequiredScope string
}

// Authenticate returns the principal for r. Errors are ErrNoCredentials,
// ErrBadCredentials (with a loggable reason wrapped inside), ErrAccountDisabled,
// ErrIntrospectionUnavailable, or an internal error.
func (a *Authenticator) Authenticate(r *http.Request) (*Principal, error) {
	ctx := r.Context()

	if h := r.Header.Get("Authorization"); h != "" {
		// Presenting an Authorization header commits the request to it: never fall
		// back to the cookie, or an attacker's request could mix the two.
		scheme, cred, ok := strings.Cut(h, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(cred) == "" {
			return nil, fmt.Errorf("%w: unsupported Authorization header", ErrBadCredentials)
		}
		return a.bearer(ctx, strings.TrimSpace(cred))
	}
	if key := r.Header.Get("X-API-Key"); key != "" {
		return a.apiKey(ctx, key)
	}
	if c, err := r.Cookie(a.Sessions.CookieName); err == nil && c.Value != "" {
		p, err := a.Sessions.Lookup(ctx, c.Value)
		if err != nil {
			if errors.Is(err, ErrNoSession) {
				return nil, fmt.Errorf("%w: %w", ErrBadCredentials, err)
			}
			return nil, err
		}
		u, err := a.Store.GetUser(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		if u.DisabledAt != nil {
			return nil, ErrAccountDisabled
		}
		p.Sub = u.IdentitySub
		return p, nil
	}
	return nil, ErrNoCredentials
}

func (a *Authenticator) bearer(ctx context.Context, cred string) (*Principal, error) {
	if strings.HasPrefix(cred, PATPrefix) {
		return a.personalToken(ctx, cred)
	}
	if strings.HasPrefix(cred, "tr_") {
		return a.apiKey(ctx, cred)
	}
	tok, err := a.Verifier.Verify(ctx, cred)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			return nil, fmt.Errorf("%w: %w", ErrBadCredentials, err)
		}
		return nil, err
	}
	u, err := a.userFor(ctx, tok.Sub, tok.Username, tok.Email)
	if err != nil {
		return nil, err
	}
	return &Principal{UserID: u.ID, Sub: u.IdentitySub, Method: MethodJWT}, nil
}

func (a *Authenticator) apiKey(ctx context.Context, key string) (*Principal, error) {
	if !a.Introspector.Enabled() {
		return nil, fmt.Errorf("%w: API keys are not enabled", ErrBadCredentials)
	}
	info, err := a.Introspector.Check(ctx, key)
	if err != nil {
		return nil, err
	}
	if !info.Active {
		return nil, fmt.Errorf("%w: inactive api key", ErrBadCredentials)
	}
	if a.RequiredScope != "" && !contains(info.Scopes, a.RequiredScope) {
		return nil, fmt.Errorf("%w: api key lacks scope %s", ErrBadCredentials, a.RequiredScope)
	}
	u, err := a.userFor(ctx, info.Sub, "", "")
	if err != nil {
		return nil, err
	}
	return &Principal{UserID: u.ID, Sub: u.IdentitySub, Method: MethodAPIKey, KeyID: info.KeyID}, nil
}

// userFor finds the local account for an identity subject, creating it the first
// time the subject is seen. The existing row is not rewritten on every request;
// profile fields refresh at login.
func (a *Authenticator) userFor(ctx context.Context, sub, username, email string) (db.User, error) {
	u, err := a.Store.GetUserBySub(ctx, sub)
	if err == nil {
		if u.DisabledAt != nil {
			return db.User{}, ErrAccountDisabled
		}
		return u, nil
	}
	if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return db.User{}, err
	}
	return a.Store.UpsertUserBySub(ctx, db.UpsertUserBySubParams{
		IdentitySub: sub, Username: clip(username, 100), Email: nonEmpty(clip(email, 320)),
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
