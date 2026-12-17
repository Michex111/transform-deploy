package edge_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
)

var reLabel = regexp.MustCompile(`^[a-z]([a-z0-9-]*[a-z0-9])?$`)

func TestPlatformNamesJoinServiceEnvironmentAndOrganization(t *testing.T) {
	if got := edge.PlatformLabel("api", "production", "acme", true); got != "api-acme" {
		t.Fatalf("%q", got)
	}
	if got := edge.PlatformLabel("api", "staging", "acme", false); got != "api-staging-acme" {
		t.Fatalf("%q", got)
	}
	if got := edge.PlatformHostname("api-acme", "apps.example.com"); got != "api-acme.apps.example.com" {
		t.Fatalf("%q", got)
	}
}

func TestLongNamesAreShortenedToOneLabelAndStayDistinct(t *testing.T) {
	org := strings.Repeat("o", 30)
	owner := map[string]string{} // label -> the inputs that made it
	names := []string{strings.Repeat("a", 32), strings.Repeat("a", 31) + "b", strings.Repeat("a", 30) + "bc", "short"}
	envs := []string{"production", strings.Repeat("e", 31), strings.Repeat("e", 30) + "f"}
	for _, svc := range names {
		for _, env := range envs {
			for _, def := range []bool{true, false} {
				l := edge.PlatformLabel(svc, env, org, def)
				if len(l) > 63 || !reLabel.MatchString(l) {
					t.Fatalf("%q is not a DNS label", l)
				}
				if !strings.HasSuffix(l, "-"+org) {
					t.Fatalf("%q lost the organization", l)
				}
				who := svc
				if !def {
					who += "/" + env // the default environment's name does not include the environment
				}
				if prev, dup := owner[l]; dup && prev != who {
					t.Fatalf("%q is the name of both %q and %q", l, prev, who)
				}
				owner[l] = who
			}
		}
	}
	// Two long names that agree on their first 50 characters must not collide.
	a := edge.PlatformLabel(strings.Repeat("x", 31)+"1", "staging-environment-name-is-long", "acme-organization-slug-long", false)
	b := edge.PlatformLabel(strings.Repeat("x", 31)+"2", "staging-environment-name-is-long", "acme-organization-slug-long", false)
	if a == b || len(a) > 63 || len(b) > 63 {
		t.Fatalf("%q %q", a, b)
	}
}

func TestACollisionIsSettledWithTheServiceEnvironmentsOwnId(t *testing.T) {
	id := uuid.MustParse("0a1b2c3d-0000-0000-0000-000000000000")
	got := edge.WithSuffix("api-acme", id)
	if got != "api-acme-0a1b2c" {
		t.Fatalf("%q", got)
	}
	long := edge.PlatformLabel(strings.Repeat("a", 32), "production", strings.Repeat("o", 30), true)
	if l := edge.WithSuffix(long, id); len(l) > 63 || !reLabel.MatchString(l) || !strings.HasSuffix(l, "-0a1b2c") {
		t.Fatalf("%q", l)
	}
	if x, y := uuid.New(), uuid.New(); edge.WithSuffix("a-b", x) == edge.WithSuffix("a-b", y) {
		t.Fatal("suffixes should differ")
	}
}

func TestWhichHostnamesAUserMayClaim(t *testing.T) {
	const platform = "apps.example.com"
	for _, ok := range []string{"app.example.org", "www.my-site.io", "a.bc", "xn--bcher-kva.example.org", "deep.sub.domain.example.co.uk", "x1.example.com"} {
		if err := edge.ValidCustomHostname(ok, platform); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for name, bad := range map[string]string{
		"upper case":         "App.Example.com",
		"one label":          "localhost",
		"ip":                 "192.0.2.10",
		"ipv6":               "2001:db8::1",
		"the platform":       "apps.example.com",
		"under the platform": "evil-acme.apps.example.com",
		"deeper under it":    "a.b.apps.example.com",
		"underscore":         "my_app.example.org",
		"space":              "my app.example.org",
		"slash":              "example.org/x",
		"port":               "example.org:8080",
		"empty label":        "a..example.org",
		"leading dash":       "-a.example.org",
		"trailing dash":      "a-.example.org",
		"long label":         strings.Repeat("a", 64) + ".example.org",
		"long name":          strings.Repeat("a.", 130) + "org",
		"numeric tld":        "example.123",
		".local":             "printer.local",
		".internal":          "db.internal",
		".localhost":         "app.localhost",
		"unicode":            "bücher.example.org",
		"empty":              "",
	} {
		if err := edge.ValidCustomHostname(bad, platform); err == nil {
			t.Errorf("%s: %q was accepted", name, bad)
		}
	}
	// A name that merely ends in the platform's text is somebody else's domain.
	if err := edge.ValidCustomHostname("notapps.example.com", platform); err != nil {
		t.Errorf("a different domain was refused: %v", err)
	}
}

func TestHostHeadersAreNormalizedOrRefused(t *testing.T) {
	for in, want := range map[string]string{
		"Api-Acme.Apps.Example.com":      "api-acme.apps.example.com",
		"api-acme.apps.example.com:8443": "api-acme.apps.example.com",
		"api-acme.apps.example.com.":     "api-acme.apps.example.com",
		"API.example.org:80":             "api.example.org",
	} {
		if got, ok := edge.NormalizeHost(in); !ok || got != want {
			t.Errorf("%q -> %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "[::1]:80", "[2001:db8::1]", "a b.example.org", "a/b", "a@b.example.org", "ex_ample.org", strings.Repeat("a", 254), "\x00", "a.example.org\r\nX: y"} {
		if got, ok := edge.NormalizeHost(bad); ok {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestTheChallengeRecord(t *testing.T) {
	if edge.ChallengeName("app.example.org") != "_transform-challenge.app.example.org" {
		t.Fatal(edge.ChallengeName("app.example.org"))
	}
	if edge.ChallengeValue("tok") != "transform-verify=tok" {
		t.Fatal(edge.ChallengeValue("tok"))
	}
}
