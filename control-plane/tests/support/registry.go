package support

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"transform-deploy/control-plane/internal/registry"
)

// RegistryRig is a token endpoint plus a registry that trusts it.
type RegistryRig struct {
	Addr    string // host:port of the registry
	Key     *registry.Key
	Tickets registry.Tickets
	Token   *httptest.Server // the control plane's token endpoint
	// Realm is the token endpoint as clients are told to reach it. It names the
	// host (localhost) instead of an IP address, because the registry client
	// library refuses token servers at private IP literals.
	Realm   string
	Service string
	Issuer  string
}

// Ticket mints a ticket for the rig.
func (r *RegistryRig) Ticket(t testing.TB, grants []registry.Grant, ttl time.Duration) string {
	t.Helper()
	tk, err := r.Tickets.Mint("test", grants, ttl, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// Client is a registry client for the rig (plain http).
func (r *RegistryRig) Client() *registry.Client {
	return &registry.Client{Addr: r.Addr, Insecure: true}
}

func newRig(t testing.TB, ticketSecret []byte) *RegistryRig {
	t.Helper()
	key, err := registry.InitKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if ticketSecret == nil {
		ticketSecret = []byte("0123456789abcdef0123456789abcdef")
	}
	rig := &RegistryRig{Key: key, Tickets: registry.Tickets{Secret: ticketSecret}, Service: "transform-registry", Issuer: "transform-cp"}
	mux := http.NewServeMux()
	mux.Handle("GET /registry/token", &registry.TokenServer{Key: key, Tickets: rig.Tickets, Service: rig.Service, Issuer: rig.Issuer})
	rig.Token = httptest.NewServer(mux)
	t.Cleanup(rig.Token.Close)
	rig.Realm = strings.Replace(rig.Token.URL, "127.0.0.1", "localhost", 1) + "/registry/token"
	return rig
}

// MemRegistry is a registry in this process that enforces the same token rules
// as the real one (signature, issuer, audience, expiry, and the access list for
// the repository and action). It makes the many tests that only need "a
// registry that checks tokens" fast; RealRegistry checks the real thing.
func MemRegistry(t testing.TB) *RegistryRig {
	t.Helper()
	rig := newRig(t, nil)
	jwks, _ := rig.Key.JWKS()
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(jwks, &set); err != nil {
		t.Fatal(err)
	}
	inner := ggcrregistry.New()
	challenge := func(w http.ResponseWriter, scope string) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+rig.Realm+`",service="`+rig.Service+`"`+scope)
		w.WriteHeader(http.StatusUnauthorized)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo, action := "", "pull"
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			action = "push"
		}
		if p := strings.TrimPrefix(r.URL.Path, "/v2/"); p != r.URL.Path && p != "" {
			for _, marker := range []string{"/blobs/", "/manifests/", "/tags/"} {
				if i := strings.Index(p, marker); i > 0 {
					repo = p[:i]
				}
			}
		}
		scope := ""
		if repo != "" {
			scope = `,scope="repository:` + repo + `:` + action + `"`
		}
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			challenge(w, scope)
			return
		}
		tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			challenge(w, scope)
			return
		}
		var claims jwt.Claims
		var extra struct {
			Access []registry.Access `json:"access"`
		}
		if err := tok.Claims(set.Keys[0].Public(), &claims, &extra); err != nil ||
			claims.ValidateWithLeeway(jwt.Expected{Issuer: rig.Issuer, AnyAudience: []string{rig.Service}, Time: time.Now()}, 5*time.Second) != nil {
			challenge(w, scope)
			return
		}
		if repo != "" {
			allowed := false
			for _, a := range extra.Access {
				if a.Type == "repository" && a.Name == repo {
					for _, act := range a.Actions {
						allowed = allowed || act == action
					}
				}
			}
			if !allowed {
				challenge(w, scope)
				return
			}
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	rig.Addr = u.Host
	return rig
}

// RealRegistry runs the stock registry:3 container, configured to trust the
// control plane's tokens. Needs DOCKER_TESTS=1.
func RealRegistry(t testing.TB) *RegistryRig { return RealRegistryWith(t, nil) }

// RealRegistryWith is RealRegistry whose token endpoint accepts the tickets made
// from ticketSecret, so a control plane under test can hand out credentials for it.
func RealRegistryWith(t testing.TB, ticketSecret []byte) *RegistryRig {
	t.Helper()
	RequireDocker(t)
	rig := newRig(t, ticketSecret)
	jwks, err := rig.Key.JWKS()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctr, err := testcontainers.Run(ctx, "registry:3",
		testcontainers.WithName("cp-it-registry-"+randHex(4)),
		testcontainers.WithLabels(map[string]string{"cp-it": "true"}),
		testcontainers.WithExposedPorts("5000/tcp"),
		testcontainers.WithEnv(map[string]string{
			"REGISTRY_AUTH_TOKEN_REALM":   rig.Realm,
			"REGISTRY_AUTH_TOKEN_SERVICE": rig.Service,
			"REGISTRY_AUTH_TOKEN_ISSUER":  rig.Issuer,
			"REGISTRY_AUTH_TOKEN_JWKS":    "/etc/cp/jwks.json",
		}),
		testcontainers.WithFiles(testcontainers.ContainerFile{Reader: strings.NewReader(string(jwks)), ContainerFilePath: "/etc/cp/jwks.json", FileMode: 0o644}),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.PortBindings = network.PortMap{network.MustParsePort("5000/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/v2/").WithPort("5000/tcp").WithStatusCodeMatcher(func(s int) bool { return s == http.StatusUnauthorized }).WithStartupTimeout(60*time.Second)),
	)
	if ctr != nil {
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = ctr.Terminate(c)
		})
	}
	if err != nil {
		t.Fatalf("start registry: %v", err)
	}
	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := ctr.MappedPort(ctx, "5000/tcp")
	if err != nil {
		t.Fatal(err)
	}
	rig.Addr = net.JoinHostPort(host, port.Port())
	return rig
}
