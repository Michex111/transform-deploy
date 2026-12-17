package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// ErrNoSession means the cookie is missing, unknown, expired or idle too long.
var ErrNoSession = errors.New("no valid session")

// Sessions manages browser sessions. The cookie holds 32 random bytes; the
// database holds only their SHA-256, so a database leak does not yield sessions.
type Sessions struct {
	Store      *store.Store
	Secret     []byte // derives CSRF tokens
	CookieName string
	Secure     bool
	TTL        time.Duration // absolute lifetime
	IdleTTL    time.Duration // lifetime since last use
	Now        func() time.Time
}

// touchEvery limits how often a busy session writes to the database.
const touchEvery = time.Minute

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Create starts a session for userID and returns the cookie value.
func (s *Sessions) Create(ctx context.Context, userID uuid.UUID, userAgent string) (token string, expires time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("session token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	expires = now.Add(s.TTL)
	idle := minTime(now.Add(s.IdleTTL), expires)
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	if _, err := s.Store.CreateSession(ctx, db.CreateSessionParams{
		TokenHash: hashToken(token), UserID: userID, ExpiresAt: expires, IdleExpiresAt: idle, UserAgent: userAgent,
	}); err != nil {
		return "", time.Time{}, fmt.Errorf("create session: %w", err)
	}
	return token, expires, nil
}

// Lookup validates a cookie value and extends the idle deadline.
func (s *Sessions) Lookup(ctx context.Context, token string) (*Principal, error) {
	if len(token) < 20 || len(token) > 100 {
		return nil, ErrNoSession
	}
	row, err := s.Store.GetSessionByHash(ctx, hashToken(token))
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, ErrNoSession
		}
		return nil, err
	}
	now := s.now()
	if now.Sub(row.LastSeenAt) > touchEvery {
		idle := minTime(now.Add(s.IdleTTL), row.ExpiresAt)
		if err := s.Store.TouchSession(ctx, db.TouchSessionParams{ID: row.ID, IdleExpiresAt: idle}); err != nil {
			return nil, err
		}
	}
	return &Principal{UserID: row.UserID, Method: MethodSession, SessionID: row.ID, CSRF: s.CSRFToken(token)}, nil
}

// Destroy ends the session. Unknown tokens are ignored.
func (s *Sessions) Destroy(ctx context.Context, token string) error {
	return s.Store.DeleteSessionByHash(ctx, hashToken(token))
}

// CSRFToken derives the token a page must echo in X-CSRF-Token. It is bound to
// the session (an attacker without the cookie cannot compute it) and needs no storage.
func (s *Sessions) CSRFToken(sessionToken string) string {
	m := hmac.New(sha256.New, s.Secret)
	m.Write([]byte("csrf\x00"))
	m.Write(hashToken(sessionToken))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// CheckCSRF compares in constant time.
func CheckCSRF(want, got string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// SetCookie writes the session cookie.
func (s *Sessions) SetCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the https public URL; plain http is allowed only in development
		Name: s.CookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// ClearCookie expires the session cookie.
func (s *Sessions) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the https public URL; plain http is allowed only in development
		Name: s.CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode,
	})
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
