package auth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// ErrIntrospectionUnavailable means identity could not answer. The caller should
// respond 503, not 401: a valid key must not look revoked because identity is down.
var ErrIntrospectionUnavailable = errors.New("api key introspection unavailable")

// KeyInfo is the part of an RFC 7662 answer the control plane uses.
type KeyInfo struct {
	Active bool
	Sub    string
	KeyID  string
	Scopes []string
	Exp    time.Time // zero = no expiry
}

// LooksLikeAPIKey reports whether s has the shape of an identity API key:
// "tr_" then URL-safe characters, 40 to 80 long. It exists so garbage is rejected
// without a network call to identity.
func LooksLikeAPIKey(s string) bool {
	if len(s) < 40 || len(s) > 80 || !strings.HasPrefix(s, "tr_") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// Introspector asks identity whether an API key is active.
//
// Answers are cached by the SHA-256 of the key (never the key itself): active
// keys for posTTL (but never past the key's own expiry), inactive ones for the
// much shorter negTTL. A revoked key therefore keeps working for up to posTTL.
type Introspector struct {
	Provider     *Provider
	ClientID     string
	ClientSecret string
	PosTTL       time.Duration
	NegTTL       time.Duration
	Now          func() time.Time
	MaxEntries   int // cache bound; 0 means 10000

	sf    singleflight.Group
	mu    sync.Mutex
	cache map[[32]byte]cacheEntry
}

type cacheEntry struct {
	info    KeyInfo
	expires time.Time
}

const defaultCacheSize = 10000

// Enabled reports whether credentials for introspection are configured.
func (i *Introspector) Enabled() bool { return i != nil && i.ClientID != "" }

func (i *Introspector) now() time.Time {
	if i.Now != nil {
		return i.Now()
	}
	return time.Now()
}

// Check returns whether key is an active API key.
func (i *Introspector) Check(ctx context.Context, key string) (KeyInfo, error) {
	if !LooksLikeAPIKey(key) {
		return KeyInfo{}, nil
	}
	h := sha256.Sum256([]byte(key))
	if info, ok := i.cached(h); ok {
		return info, nil
	}
	v, err, _ := i.sf.Do(string(h[:]), func() (any, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		info, err := i.fetch(cctx, key)
		if err != nil {
			return nil, err
		}
		i.store(h, info)
		return info, nil
	})
	if err != nil {
		return KeyInfo{}, err
	}
	return v.(KeyInfo), nil
}

func (i *Introspector) cached(h [32]byte) (KeyInfo, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	e, ok := i.cache[h]
	if !ok {
		return KeyInfo{}, false
	}
	if !i.now().Before(e.expires) {
		delete(i.cache, h)
		return KeyInfo{}, false
	}
	return e.info, true
}

func (i *Introspector) store(h [32]byte, info KeyInfo) {
	ttl := i.NegTTL
	if info.Active {
		ttl = i.PosTTL
	}
	exp := i.now().Add(ttl)
	if info.Active && !info.Exp.IsZero() && info.Exp.Before(exp) {
		exp = info.Exp
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.cache == nil {
		i.cache = make(map[[32]byte]cacheEntry)
	}
	limit := i.MaxEntries
	if limit == 0 {
		limit = defaultCacheSize
	}
	if len(i.cache) >= limit {
		now := i.now()
		for k, e := range i.cache {
			if !now.Before(e.expires) {
				delete(i.cache, k)
			}
		}
		if len(i.cache) >= limit {
			return // full of live entries: skip caching rather than grow without bound
		}
	}
	i.cache[h] = cacheEntry{info: info, expires: exp}
}

func (i *Introspector) fetch(ctx context.Context, key string) (KeyInfo, error) {
	endpoint, err := i.Provider.IntrospectionURL(ctx)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("%w: %w", ErrIntrospectionUnavailable, err)
	}
	form := url.Values{"token": {key}, "token_type_hint": {"api_key"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return KeyInfo{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(i.ClientID, i.ClientSecret)
	resp, err := i.Provider.Client().Do(req)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("%w: %w", ErrIntrospectionUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// 401 here means OUR credentials are wrong: an operator problem, not a bad key.
		return KeyInfo{}, fmt.Errorf("%w: status %d", ErrIntrospectionUnavailable, resp.StatusCode)
	}
	var body struct {
		Active bool   `json:"active"`
		Sub    string `json:"sub"`
		KeyID  string `json:"key_id"`
		Scope  string `json:"scope"`
		Exp    int64  `json:"exp"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return KeyInfo{}, fmt.Errorf("%w: decode: %w", ErrIntrospectionUnavailable, err)
	}
	if !body.Active || body.Sub == "" {
		return KeyInfo{}, nil
	}
	info := KeyInfo{Active: true, Sub: body.Sub, KeyID: body.KeyID, Scopes: strings.Fields(body.Scope)}
	if body.Exp > 0 {
		info.Exp = time.Unix(body.Exp, 0)
		if !info.Exp.After(i.now()) {
			return KeyInfo{}, nil
		}
	}
	return info, nil
}
