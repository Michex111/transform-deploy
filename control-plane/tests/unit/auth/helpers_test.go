package auth_test

import (
	"net/http"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

type env struct {
	idp      *fakeoidc.Server
	provider *auth.Provider
	keys     *auth.KeySet
	verifier *auth.Verifier
}

func newEnv(t *testing.T) *env {
	t.Helper()
	idp := fakeoidc.New(t)
	client := &http.Client{Timeout: 5 * time.Second}
	prov := auth.NewProvider(idp.Issuer(), client)
	keys := auth.NewKeySet(prov.JWKSURI, client)
	keys.MinRefresh = 0 // tests that care about the cooldown set it themselves
	return &env{
		idp: idp, provider: prov, keys: keys,
		verifier: &auth.Verifier{
			Keys: keys, Issuer: idp.Issuer(), Audiences: []string{fakeoidc.DefaultAudience},
			Scope: "api:full", Skew: 30 * time.Second,
		},
	}
}
