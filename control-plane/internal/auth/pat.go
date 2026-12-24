package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store"
)

// PATPrefix starts every personal access token.
const PATPrefix = "trf_pat_"

var rePAT = regexp.MustCompile(`^trf_pat_[A-Za-z0-9]{32}$`)

const patAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// NewPersonalToken makes a token value: the prefix and 32 random letters and digits (190 bits). Only its hash is
// stored.
func NewPersonalToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := []byte(PATPrefix)
	for _, c := range b {
		// 256 is not a multiple of 62; the bias this leaves is below 2^-1 per character and irrelevant at 190 bits.
		out = append(out, patAlphabet[int(c)%len(patAlphabet)])
	}
	return string(out), nil
}

// HashPersonalToken is what is stored for a token.
func HashPersonalToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// personalToken authenticates a personal access token: it stands for its user, like an API key, within its scope.
func (a *Authenticator) personalToken(ctx context.Context, cred string) (*Principal, error) {
	if !rePAT.MatchString(cred) {
		return nil, fmt.Errorf("%w: malformed personal access token", ErrBadCredentials)
	}
	t, err := a.Store.GetPersonalTokenByHash(ctx, HashPersonalToken(cred))
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, fmt.Errorf("%w: unknown personal access token", ErrBadCredentials)
		}
		return nil, err
	}
	if t.ExpiresAt != nil && !t.ExpiresAt.After(time.Now()) {
		return nil, fmt.Errorf("%w: expired personal access token", ErrBadCredentials)
	}
	if t.DisabledAt != nil {
		return nil, ErrAccountDisabled
	}
	_ = a.Store.TouchPersonalToken(ctx, t.ID) // best effort: a lost write only delays "last used"
	p := &Principal{UserID: t.UserID, Sub: t.IdentitySub, Method: MethodAPIKey, KeyID: "pat:" + t.ID.String(), PersonalToken: true, TokenCreatedAt: t.CreatedAt}
	if t.OrgID.Valid {
		p.OrgScope = t.OrgID.UUID
	}
	return p, nil
}

// InScope reports whether the principal may act in an organization: always, unless a personal access token is scoped
// to another one.
func (p *Principal) InScope(org uuid.UUID) bool { return p.OrgScope == uuid.Nil || p.OrgScope == org }
