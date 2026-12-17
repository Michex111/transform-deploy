package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Errors callers can act on.
var (
	// ErrUnavailable means no key ring is configured.
	ErrUnavailable = errors.New("secrets are not configured: set CP_SECRETS_KEYS")
	// ErrCorrupt means a value or key did not open: wrong key, wrong place, or tampering.
	ErrCorrupt = errors.New("secret does not decrypt")
)

const (
	formatV1  = 1
	dekBytes  = 32
	dekTTL    = 5 * time.Minute
	maxCached = 4096
)

var reKeyID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,31}$`)

// Ring holds key encryption keys. The first is used to wrap new data keys.
type Ring struct {
	ids  []string
	keys map[string][]byte
}

// ParseRing reads "id:base64key,id2:base64key". A bare base64 key (no id) is
// accepted and named "k1". Every key is 32 bytes.
func ParseRing(spec string) (*Ring, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, ErrUnavailable
	}
	r := &Ring{keys: map[string][]byte{}}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, enc := "k1", part
		if i := strings.Index(part, ":"); i >= 0 {
			id, enc = part[:i], part[i+1:]
		}
		if !reKeyID.MatchString(id) {
			return nil, fmt.Errorf("secrets key id %q: letters, digits, '.', '_' and '-' only", id)
		}
		if _, dup := r.keys[id]; dup {
			return nil, fmt.Errorf("secrets key id %q is listed twice", id)
		}
		key, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			if key, err = base64.RawStdEncoding.DecodeString(enc); err != nil {
				return nil, fmt.Errorf("secrets key %q is not base64", id)
			}
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("secrets key %q must be 32 bytes (got %d)", id, len(key))
		}
		r.ids = append(r.ids, id)
		r.keys[id] = key
	}
	if len(r.ids) == 0 {
		return nil, ErrUnavailable
	}
	return r, nil
}

// GenerateKey returns a new random key in the form CP_SECRETS_KEYS accepts.
func GenerateKey(id string) (string, error) {
	if !reKeyID.MatchString(id) {
		return "", fmt.Errorf("invalid key id %q", id)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return id + ":" + base64.StdEncoding.EncodeToString(b), nil
}

// Active is the id of the key that wraps new data keys.
func (r *Ring) Active() string { return r.ids[0] }

func gcm(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func seal(key, plaintext, aad []byte) ([]byte, error) {
	a, err := gcm(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+a.NonceSize(), 1+a.NonceSize()+len(plaintext)+a.Overhead())
	out[0] = formatV1
	if _, err := rand.Read(out[1 : 1+a.NonceSize()]); err != nil {
		return nil, err
	}
	return a.Seal(out, out[1:1+a.NonceSize()], plaintext, aad), nil //nolint:gosec // the nonce was just filled from crypto/rand above
}

func open(key, sealed, aad []byte) ([]byte, error) {
	a, err := gcm(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < 1+a.NonceSize()+a.Overhead() || sealed[0] != formatV1 {
		return nil, ErrCorrupt
	}
	n := 1 + a.NonceSize()
	pt, err := a.Open(nil, sealed[1:n], sealed[n:], aad)
	if err != nil {
		return nil, ErrCorrupt
	}
	return pt, nil
}

func dekAAD(org uuid.UUID, keyID string) []byte {
	return []byte("transform-dek-v1|" + org.String() + "|" + keyID)
}

// valueAAD binds a value to its organization, service environment and name.
func valueAAD(org, serviceEnv uuid.UUID, name string) []byte {
	return []byte("transform-value-v1|" + org.String() + "|" + serviceEnv.String() + "|" + name)
}

// Vault seals and opens values. It is safe for concurrent use.
type Vault struct {
	Store *store.Store
	Ring  *Ring
	Now   func() time.Time

	mu    sync.Mutex
	cache map[uuid.UUID]cachedDEK
}

type cachedDEK struct {
	dek     []byte
	expires time.Time
}

// New returns a vault.
func New(st *store.Store, ring *Ring) *Vault {
	return &Vault{Store: st, Ring: ring, cache: map[uuid.UUID]cachedDEK{}}
}

func (v *Vault) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// dek returns the organization's data key, creating it on first use.
func (v *Vault) dek(ctx context.Context, org uuid.UUID) ([]byte, error) {
	if v == nil || v.Ring == nil {
		return nil, ErrUnavailable
	}
	v.mu.Lock()
	if c, ok := v.cache[org]; ok && v.now().Before(c.expires) {
		v.mu.Unlock()
		return c.dek, nil
	}
	v.mu.Unlock()

	row, err := v.Store.GetOrgKey(ctx, org)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		fresh := make([]byte, dekBytes)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		id := v.Ring.Active()
		wrapped, err := seal(v.Ring.keys[id], fresh, dekAAD(org, id))
		if err != nil {
			return nil, err
		}
		// Two replicas may race to create it; the loser reads the winner's.
		row, err = v.Store.InsertOrgKey(ctx, db.InsertOrgKeyParams{OrgID: org, KeyID: id, Wrapped: wrapped})
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			row, err = v.Store.GetOrgKey(ctx, org)
		}
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	kek, ok := v.Ring.keys[row.KeyID]
	if !ok {
		return nil, fmt.Errorf("%w: organization key was wrapped by %q, which is not in CP_SECRETS_KEYS", ErrCorrupt, row.KeyID)
	}
	dek, err := open(kek, row.Wrapped, dekAAD(org, row.KeyID))
	if err != nil {
		return nil, fmt.Errorf("organization key: %w", err)
	}
	v.mu.Lock()
	if len(v.cache) >= maxCached {
		clear(v.cache)
	}
	v.cache[org] = cachedDEK{dek: dek, expires: v.now().Add(dekTTL)}
	v.mu.Unlock()
	return dek, nil
}

// Seal encrypts a value for (org, serviceEnv, name).
func (v *Vault) Seal(ctx context.Context, org, serviceEnv uuid.UUID, name string, value []byte) ([]byte, error) {
	dek, err := v.dek(ctx, org)
	if err != nil {
		return nil, err
	}
	return seal(dek, value, valueAAD(org, serviceEnv, name))
}

// Open decrypts a value sealed for (org, serviceEnv, name).
func (v *Vault) Open(ctx context.Context, org, serviceEnv uuid.UUID, name string, sealed []byte) ([]byte, error) {
	dek, err := v.dek(ctx, org)
	if err != nil {
		return nil, err
	}
	return open(dek, sealed, valueAAD(org, serviceEnv, name))
}

// Rewrap wraps every organization's data key with the ring's active key, so the
// older keys can be retired. Values are not touched. It returns how many keys
// changed. It is safe to run while the control plane serves requests.
func (v *Vault) Rewrap(ctx context.Context) (int, error) {
	rows, err := v.Store.ListOrgKeys(ctx)
	if err != nil {
		return 0, err
	}
	active, n := v.Ring.Active(), 0
	for _, row := range rows {
		if row.KeyID == active {
			continue
		}
		kek, ok := v.Ring.keys[row.KeyID]
		if !ok {
			return n, fmt.Errorf("organization %s: key %q is not in CP_SECRETS_KEYS", row.OrgID, row.KeyID)
		}
		dek, err := open(kek, row.Wrapped, dekAAD(row.OrgID, row.KeyID))
		if err != nil {
			return n, fmt.Errorf("organization %s: %w", row.OrgID, err)
		}
		wrapped, err := seal(v.Ring.keys[active], dek, dekAAD(row.OrgID, active))
		if err != nil {
			return n, err
		}
		if err := v.Store.SetOrgKey(ctx, db.SetOrgKeyParams{OrgID: row.OrgID, KeyID: active, Wrapped: wrapped}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
