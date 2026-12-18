package api_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
)

// refilling at one token every ten seconds means nothing refills during a test.
func slow(class string, burst int) []support.AppOption {
	return []support.AppOption{
		support.WithEnv("CP_RATE_"+class+"_PER_MIN", "6"),
		support.WithEnv("CP_RATE_"+class+"_BURST", strconv.Itoa(burst)),
	}
}

func limited(t *testing.T, app *support.App, class string) float64 {
	t.Helper()
	// cp_rate_limited_total is served from the app's registry.
	c, err := app.App.Metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range c {
		if f.GetName() != "cp_rate_limited_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "class" && l.GetValue() == class {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func TestAUserWhoRequestsTooMuchIsToldHowLongToWait(t *testing.T) {
	w := newWorldWith(t, slow("API", 5)...)
	u := w.spare[0]
	var refused int
	for i := range 8 {
		r := u.Do("GET", "/api/v1/me", nil)
		switch r.Status {
		case 200:
			if refused > 0 {
				t.Fatalf("request %d succeeded after a refusal", i)
			}
		case 429:
			refused++
			if r.Code() != "rate_limited" {
				t.Errorf("code %q: %s", r.Code(), r.Body)
			}
			if ra := r.Header.Get("Retry-After"); ra == "" || ra == "0" {
				t.Errorf("Retry-After %q", ra)
			}
		default:
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	// newActor spent one request, so the burst of five leaves four before the first refusal.
	if refused != 4 {
		t.Errorf("refused %d of 8, want 4", refused)
	}
	// Another user has a bucket of their own.
	if r := w.spare[1].Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Errorf("a different user was limited: %d", r.Status)
	}
	if limited(t, w.app, "api") < 4 {
		t.Errorf("the refusals are counted: %v", limited(t, w.app, "api"))
	}
}

func TestCostlyOperationsHaveATighterLimitThanOrdinaryOnes(t *testing.T) {
	app := support.StartApp(t, slow("HEAVY", 3)...)
	u := newActor(t, app, "builder")
	for i := range 3 {
		if r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": fmt.Sprintf("heavy-%d", i), "name": "x"}); r.Status != 201 {
			t.Fatalf("create %d: %d %s", i, r.Status, r.Body)
		}
	}
	r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "heavy-3", "name": "x"})
	if r.Status != 429 || r.Code() != "rate_limited" || r.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := u.Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Errorf("ordinary requests are not charged to the costly bucket: %d", r.Status)
	}
	if got := limited(t, app, "heavy"); got != 1 {
		t.Errorf("heavy refusals counted: %v", got)
	}
}

func TestUnauthenticatedEndpointsAreLimitedPerClientAddress(t *testing.T) {
	app := support.StartApp(t, slow("ANON", 3)...)
	for i := range 3 {
		if r := app.Anonymous("GET", "/api/v1/cli/config", nil); r.Status != 200 {
			t.Fatalf("request %d: %d %s", i, r.Status, r.Body)
		}
	}
	r := app.Anonymous("GET", "/api/v1/cli/config", nil)
	if r.Status != 429 || r.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A client cannot dodge the limit by naming itself: nobody is a trusted proxy here.
	for i := range 3 {
		if r := app.Anonymous("GET", "/api/v1/cli/config", nil, "X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i)); r.Status != 429 {
			t.Fatalf("a forged X-Forwarded-For got through: %d", r.Status)
		}
	}
	// Sign-in and deploy hooks share the address's bucket: they are what a guesser would hit.
	if r := app.Anonymous("GET", "/auth/login", nil); r.Status != 429 {
		t.Errorf("/auth/login was not limited: %d", r.Status)
	}
	if r := app.Anonymous("POST", "/hooks/deploy/hk_"+strings.Repeat("a", 43), nil); r.Status != 429 {
		t.Errorf("a deploy hook call was not limited: %d", r.Status)
	}
	// Webhooks and health checks are not part of this class.
	if r := app.Anonymous("GET", "/healthz", nil); r.Status != 200 {
		t.Errorf("healthz: %d", r.Status)
	}
	if limited(t, app, "anon") < 4 {
		t.Errorf("refusals counted: %v", limited(t, app, "anon"))
	}
}

func TestBehindATrustedProxyEachRealClientHasItsOwnBucket(t *testing.T) {
	app := support.StartApp(t, append(slow("ANON", 2), support.WithEnv("CP_TRUSTED_PROXIES", "127.0.0.1/32"))...)
	for _, client := range []string{"198.51.100.1", "198.51.100.2"} {
		for i := range 2 {
			if r := app.Anonymous("GET", "/api/v1/cli/config", nil, "X-Forwarded-For", client); r.Status != 200 {
				t.Fatalf("%s request %d: %d", client, i, r.Status)
			}
		}
		if r := app.Anonymous("GET", "/api/v1/cli/config", nil, "X-Forwarded-For", client); r.Status != 429 {
			t.Fatalf("%s should now be limited: %d", client, r.Status)
		}
	}
}

func TestAClientWhoKeepsFailingToAuthenticateIsRefusedBeforeItsCredentialsAreLooked(t *testing.T) {
	w := newWorldWith(t, slow("AUTH_FAIL", 3)...)
	bad := w.app.Bearer("not-a-token")
	for i := range 3 {
		if r := bad.Do("GET", "/api/v1/me", nil); r.Status != 401 {
			t.Fatalf("failure %d: %d %s", i, r.Status, r.Body)
		}
	}
	// The address has used up its failures: even a good token is refused now.
	r := w.owner.Do("GET", "/api/v1/me", nil)
	if r.Status != 429 || r.Code() != "rate_limited" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if limited(t, w.app, "auth_fail") < 1 {
		t.Error("not counted")
	}
}

func TestSuccessfulRequestsNeverUseUpTheFailureAllowance(t *testing.T) {
	w := newWorldWith(t, slow("AUTH_FAIL", 3)...)
	for i := range 20 {
		if r := w.owner.Do("GET", "/api/v1/me", nil); r.Status != 200 {
			t.Fatalf("request %d: %d %s", i, r.Status, r.Body)
		}
	}
}

func TestLimitsCanBeTurnedOffPerClass(t *testing.T) {
	w := newWorld(t) // the test app turns every class off
	for i := range 300 {
		if r := w.spare[0].Do("GET", "/api/v1/me", nil); r.Status != 200 {
			t.Fatalf("request %d: %d", i, r.Status)
		}
	}
}

func TestTheOwnedOrganizationCapIsConfigurable(t *testing.T) {
	app := support.StartApp(t, support.WithEnv("CP_MAX_OWNED_ORGS", "2"))
	u := newActor(t, app, "collector")
	createOrg(t, u, "one")
	createOrg(t, u, "two")
	r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "three", "name": "x"})
	if r.Status != 403 || r.Code() != "org_limit" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if want := "at most 2 organizations"; !strings.Contains(r.Body, want) {
		t.Errorf("the message should state the configured cap: %s", r.Body)
	}
}

func TestTheDeployHookCapIsConfigurable(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_MAX_DEPLOY_HOOKS", "1"))
	path := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String() + "/deploy-hooks"
	if r := w.owner.Do("POST", path, map[string]any{"name": "one", "environment": "production"}); r.Status != 201 {
		t.Fatalf("first hook: %d %s", r.Status, r.Body)
	}
	r := w.owner.Do("POST", path, map[string]any{"name": "two", "environment": "production"})
	if r.Status != 409 || r.Code() != "too_many_hooks" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
