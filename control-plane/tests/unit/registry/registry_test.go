package registry_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/registry"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func TestTicketsAreSignedAndExpire(t *testing.T) {
	tk := registry.Tickets{Secret: secret}
	now := time.Now()
	org := uuid.New()
	s, err := tk.Mint("build:1", registry.PushGrants(org), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tk.Parse(s, now)
	if err != nil || got.Subject != "build:1" || len(got.Grants) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := tk.Parse(s, now.Add(time.Minute+time.Second)); err == nil {
		t.Fatal("an expired ticket was accepted")
	}
	if _, err := (registry.Tickets{Secret: []byte("another-secret-another-secret-123")}).Parse(s, now); err == nil {
		t.Fatal("a ticket signed with another secret was accepted")
	}
	// Any change to the payload breaks the signature, including widening the grant.
	parts := strings.Split(s, ".")
	for _, forged := range []string{
		parts[0] + "." + parts[1] + "x." + parts[2],
		parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2] + "AA",
		"ct1.e30." + parts[2],
		"", "ct1.", "ct1..", "ct2." + parts[1] + "." + parts[2], strings.Repeat("a", 5000),
	} {
		if _, err := tk.Parse(forged, now); err == nil {
			t.Errorf("accepted forged ticket %.30q", forged)
		}
	}
	if _, err := (registry.Tickets{Secret: []byte("short")}).Mint("x", nil, time.Minute, now); err == nil {
		t.Fatal("a short secret was accepted")
	}
}

func TestGrantsStayInsideTheirOrganization(t *testing.T) {
	a, b, svc := uuid.New(), uuid.New(), uuid.New()
	g := registry.PushGrants(a)[0]
	if !g.Matches(registry.RepoName(a, svc)) {
		t.Fatal("a push grant does not cover its own organization's repositories")
	}
	for _, repo := range []string{
		registry.RepoName(b, svc),                  // another organization
		a.String() + "/" + svc.String() + "/extra", // deeper than one level
		a.String() + "/",                           // empty name
		a.String(),                                 // the prefix itself
		a.String() + "x/" + svc.String(),           // a longer prefix
	} {
		if g.Matches(repo) {
			t.Errorf("grant for %s covers %q", a, repo)
		}
	}
	pull := registry.PullGrants(a, svc)[0]
	if !pull.Matches(registry.RepoName(a, svc)) || pull.Matches(registry.RepoName(a, uuid.New())) {
		t.Fatal("a pull grant must cover exactly one repository")
	}
}

func TestScopesAreParsedAndNarrowed(t *testing.T) {
	for in, ok := range map[string]bool{
		"repository:a/b:pull,push": true, "repository:a/b:pull": true,
		"registry:catalog:*": false, "repository:A/b:pull": false, "repository:a/b:delete": false,
		"repository::pull": false, "repository:a//b:pull": false, "repository:../x:pull": false, "nonsense": false,
	} {
		if _, got := registry.ParseScope(in); got != ok {
			t.Errorf("ParseScope(%q) = %v, want %v", in, got, ok)
		}
	}
	org, other := uuid.New(), uuid.New()
	asked := []registry.Access{
		{Type: "repository", Name: org.String() + "/svc", Actions: []string{"pull", "push"}},
		{Type: "repository", Name: other.String() + "/svc", Actions: []string{"pull"}},
	}
	got := registry.Narrow(asked, registry.PullGrants(org, uuid.New()))
	if len(got) != 0 {
		t.Fatalf("a pull grant for another service allowed %+v", got)
	}
	got = registry.Narrow(asked, []registry.Grant{{Repo: org.String() + "/*", Actions: []string{"pull"}}})
	if len(got) != 1 || got[0].Name != org.String()+"/svc" || len(got[0].Actions) != 1 || got[0].Actions[0] != "pull" {
		t.Fatalf("push was granted by a pull-only grant: %+v", got)
	}
}

func TestKeyFilesAndPermissions(t *testing.T) {
	dir := t.TempDir()
	if _, err := registry.InitKey(dir); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, registry.KeyFile)); st.Mode().Perm() != 0o600 {
		t.Fatalf("private key mode %o", st.Mode().Perm())
	}
	if _, err := registry.InitKey(dir); err == nil {
		t.Fatal("a second init replaced the key")
	}
	if _, err := registry.LoadKey(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, registry.KeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.LoadKey(dir); err == nil {
		t.Fatal("a world-readable key was loaded")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, registry.JWKSFile))
	if strings.Contains(string(raw), `"d"`) {
		t.Fatal("the JWKS contains private key material")
	}
}

type tokenReply struct {
	Token   string `json:"token"`
	Expires int    `json:"expires_in"`
}

func tokenServer(t *testing.T) (*httptest.Server, *registry.Key, registry.Tickets) {
	t.Helper()
	key, err := registry.InitKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tk := registry.Tickets{Secret: secret}
	srv := httptest.NewServer(&registry.TokenServer{Key: key, Tickets: tk, Service: "svc", Issuer: "iss", TTL: 2 * time.Minute})
	t.Cleanup(srv.Close)
	return srv, key, tk
}

func fetch(t *testing.T, srv *httptest.Server, query, password string) (int, tokenReply) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/?"+query, nil)
	if password != "" {
		req.SetBasicAuth("transform", password)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out tokenReply
	if res.StatusCode == 200 {
		_ = json.NewDecoder(res.Body).Decode(&out)
	}
	return res.StatusCode, out
}

// claims verifies the token the way the registry does and returns its access list.
func claims(t *testing.T, key *registry.Key, tok string) []registry.Access {
	t.Helper()
	jwks, _ := key.JWKS()
	var set jose.JSONWebKeySet
	_ = json.Unmarshal(jwks, &set)
	parsed, err := jwt.ParseSigned(tok, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	var std jwt.Claims
	var extra struct {
		Access []registry.Access `json:"access"`
	}
	if err := parsed.Claims(set.Keys[0].Public(), &std, &extra); err != nil {
		t.Fatalf("the token does not verify against the published JWKS: %v", err)
	}
	if err := std.Validate(jwt.Expected{Issuer: "iss", AnyAudience: []string{"svc"}, Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if parsed.Headers[0].KeyID == "" {
		t.Fatal("no kid")
	}
	return extra.Access
}

func TestTokenEndpointIssuesOnlyWhatTheTicketAllows(t *testing.T) {
	srv, key, tk := tokenServer(t)
	orgA, orgB, svc := uuid.New(), uuid.New(), uuid.New()
	push, _ := tk.Mint("build", registry.PushGrants(orgA), time.Minute, time.Now())
	mine, theirs := registry.RepoName(orgA, svc), registry.RepoName(orgB, svc)

	status, rep := fetch(t, srv, "service=svc&scope=repository:"+mine+":pull,push&scope=repository:"+theirs+":pull,push", push)
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	acc := claims(t, key, rep.Token)
	if len(acc) != 1 || acc[0].Name != mine || len(acc[0].Actions) != 2 {
		t.Fatalf("access %+v", acc)
	}
	if rep.Expires != 120 {
		t.Fatalf("expires_in %d", rep.Expires)
	}

	// No credentials: a token that allows nothing, not an error (Docker clients expect this).
	status, rep = fetch(t, srv, "service=svc&scope=repository:"+mine+":pull", "")
	if status != 200 || len(claims(t, key, rep.Token)) != 0 {
		t.Fatalf("anonymous: %d", status)
	}
	// A forged, expired or foreign ticket is refused outright, with one answer for all.
	expired, _ := tk.Mint("x", registry.PushGrants(orgA), time.Minute, time.Now().Add(-time.Hour))
	other, _ := (registry.Tickets{Secret: []byte("another-secret-another-secret-123")}).Mint("x", registry.PushGrants(orgA), time.Minute, time.Now())
	for name, pw := range map[string]string{"expired": expired, "foreign": other, "garbage": "ct1.zzz.zzz", "plain password": "hunter2"} {
		if status, _ := fetch(t, srv, "service=svc&scope=repository:"+mine+":pull", pw); status != 401 {
			t.Errorf("%s ticket: status %d", name, status)
		}
	}
	if status, _ := fetch(t, srv, "service=other&scope=repository:"+mine+":pull", push); status != 400 {
		t.Fatalf("wrong service: %d", status)
	}
	// A pull ticket cannot become a push token.
	pull, _ := tk.Mint("host", registry.PullGrants(orgA, svc), time.Minute, time.Now())
	_, rep = fetch(t, srv, "service=svc&scope=repository:"+mine+":pull,push", pull)
	if acc := claims(t, key, rep.Token); len(acc) != 1 || len(acc[0].Actions) != 1 || acc[0].Actions[0] != "pull" {
		t.Fatalf("pull ticket produced %+v", acc)
	}
}

func TestDockerAuthIsWhatTheAgentExpects(t *testing.T) {
	enc := registry.DockerAuth("reg.example:5000", "ct1.x.y")
	raw, err := jsonB64(enc)
	if err != nil || raw["username"] == "" || raw["password"] != "ct1.x.y" || raw["serveraddress"] != "reg.example:5000" {
		t.Fatalf("%v %v", raw, err)
	}
}
