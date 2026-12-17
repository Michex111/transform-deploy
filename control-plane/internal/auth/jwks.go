package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/sync/singleflight"
)

// ErrUnknownKey means no published key has the requested kid, even after a refresh.
var ErrUnknownKey = errors.New("unknown signing key")

// KeySet caches identity's JWKS.
//
// A lookup that misses (unknown kid) triggers at most one refresh, shared between
// concurrent callers, and refreshes are spaced at least minRefresh apart, so a
// client sending random kids cannot make us hammer identity. Keys older than
// maxAge are refreshed on next use but still served if identity is unreachable.
type KeySet struct {
	// MinRefresh is the shortest gap between fetches; MaxAge is how long keys
	// count as fresh. Now exists for tests.
	MinRefresh time.Duration
	MaxAge     time.Duration
	Now        func() time.Time

	locate func(context.Context) (string, error)
	client *http.Client

	sf      singleflight.Group
	mu      sync.RWMutex
	keys    map[string]jose.JSONWebKey
	fetched time.Time // last successful fetch
	tried   time.Time // last attempt
	lastErr error     // outcome of the last attempt
}

// NewKeySet creates a cache. locate returns the JWKS URL (from discovery).
func NewKeySet(locate func(context.Context) (string, error), client *http.Client) *KeySet {
	return &KeySet{
		locate: locate, client: client,
		MinRefresh: 10 * time.Second, MaxAge: 5 * time.Minute, Now: time.Now,
	}
}

// Key returns the public key for kid.
func (k *KeySet) Key(ctx context.Context, kid string) (jose.JSONWebKey, error) {
	if key, ok, fresh := k.lookup(kid); ok && fresh {
		return key, nil
	}
	refreshErr := k.refreshIfAllowed(ctx)
	if key, ok, _ := k.lookup(kid); ok {
		return key, nil // found, possibly stale if identity is down: still the right key
	}
	if refreshErr != nil {
		return jose.JSONWebKey{}, refreshErr
	}
	return jose.JSONWebKey{}, ErrUnknownKey
}

func (k *KeySet) lookup(kid string) (key jose.JSONWebKey, ok, fresh bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	key, ok = k.keys[kid]
	return key, ok, k.Now().Sub(k.fetched) < k.MaxAge
}

func (k *KeySet) refreshIfAllowed(ctx context.Context) error {
	k.mu.RLock()
	tooSoon := !k.tried.IsZero() && k.Now().Sub(k.tried) < k.MinRefresh
	last := k.lastErr
	k.mu.RUnlock()
	if tooSoon {
		return last // report "identity unavailable" rather than "unknown key" while it is down
	}
	_, err, _ := k.sf.Do("jwks", func() (any, error) {
		// A different context than the first caller's: if that caller gives up
		// the others still need the result.
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return nil, k.fetch(fctx)
	})
	return err
}

func (k *KeySet) fetch(ctx context.Context) (err error) {
	k.mu.Lock()
	k.tried = k.Now()
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.lastErr = err
		k.mu.Unlock()
	}()

	url, err := k.locate(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch jwks: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch jwks: status %d", resp.StatusCode)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return fmt.Errorf("decode jwks: %w", err)
	}
	keys := make(map[string]jose.JSONWebKey, len(set.Keys))
	for _, key := range set.Keys {
		if key.KeyID == "" || !key.IsPublic() || !key.Valid() {
			continue // never accept a private or malformed entry, or one we cannot address
		}
		keys[key.KeyID] = key
	}
	if len(keys) == 0 {
		return errors.New("jwks has no usable keys")
	}
	k.mu.Lock()
	k.keys, k.fetched = keys, k.Now()
	k.mu.Unlock()
	return nil
}
