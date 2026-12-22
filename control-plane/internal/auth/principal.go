package auth

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Method says how a request proved who it is.
type Method string

const (
	MethodSession Method = "session"
	MethodJWT     Method = "jwt"
	MethodAPIKey  Method = "api_key"
)

// Principal is an authenticated user. It never contains a credential.
type Principal struct {
	UserID    uuid.UUID
	Sub       string // transform-identity subject
	Method    Method
	KeyID     string    // API key id, when Method is MethodAPIKey
	SessionID uuid.UUID // when Method is MethodSession
	CSRF      string    // expected CSRF token for this session (empty otherwise)
	// OrgScope limits a personal access token to one organization; zero means every organization the user is in.
	OrgScope uuid.UUID
	// PersonalToken is true for a personal access token (Method is MethodAPIKey and KeyID is "pat:<id>").
	PersonalToken bool
	// TokenCreatedAt is when a personal access token was made (a team can refuse those made before a moment).
	TokenCreatedAt time.Time
}

type ctxKey struct{}

// WithPrincipal stores p in the context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the authenticated principal, if any.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(*Principal)
	return p, ok && p != nil
}

// Role is a member's role in one organization.
type Role string

const (
	RoleViewer    Role = "viewer"
	RoleDeveloper Role = "developer"
	RoleAdmin     Role = "admin"
	RoleOwner     Role = "owner"
)

// Rank orders roles; unknown roles rank below viewer so they grant nothing.
func (r Role) Rank() int {
	switch r {
	case RoleViewer:
		return 1
	case RoleDeveloper:
		return 2
	case RoleAdmin:
		return 3
	case RoleOwner:
		return 4
	}
	return 0
}

// AtLeast reports whether r grants everything min grants.
func (r Role) AtLeast(min Role) bool { return r.Rank() >= min.Rank() && r.Rank() > 0 }

// ParseRole validates a role name.
func ParseRole(s string) (Role, bool) {
	r := Role(s)
	return r, r.Rank() > 0
}
