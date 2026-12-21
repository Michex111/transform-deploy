package sandbox_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/sandbox"
)

func p(s string) *string { return &s }

func TestTheDashboardsChecksAreTheAPIs(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{sandbox.NameError("agent-box_1"), ""},
		{sandbox.NameError("-x"), "Use up to 32 letters, numbers, - and _, starting with a letter or number."},
		{sandbox.NameError(strings.Repeat("a", 33)), "Use up to 32 letters, numbers, - and _, starting with a letter or number."},
		{sandbox.RepoError(""), ""},
		{sandbox.RepoError("https://github.com/acme/app"), ""},
		{sandbox.RepoError("git@github.com:acme/app"), "Use an https address, like https://github.com/acme/app."},
		{sandbox.RefError("release/v1.2"), ""},
		{sandbox.RefError("--upload-pack=sh"), "Use a branch, tag or commit: letters, digits, . _ / and -."},
		{sandbox.RefError("a..b"), "Use a branch, tag or commit: letters, digits, . _ / and -."},
		{sandbox.PortsError([]int{3000, 8080}), ""},
		{sandbox.PortsError([]int{3000, 3000}), "Check the ports."},
		{sandbox.PortsError([]int{1, 2, 3, 4, 5}), "Check the ports."},
		{sandbox.PortsError([]int{70000}), "Check the ports."},
		{sandbox.Size(2, 4), ""},
		{sandbox.Size(3, 4), "vCPUs can be 1, 2, 4, 8."},
		{sandbox.Size(2, 3), "Memory can be 1, 2, 4, 8, 16 GB."},
		{sandbox.Size(8, 4), "Give each vCPU at least 1 GB of memory."},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestVariablesAreCheckedInTheDashboardsWords(t *testing.T) {
	ok := []sandbox.EnvInput{{Key: "A", Value: p("1")}, {Key: "_B"}}
	if e := sandbox.EnvError(ok); e != "" {
		t.Fatal(e)
	}
	for _, c := range []struct {
		env  []sandbox.EnvInput
		want string
	}{
		{[]sandbox.EnvInput{{Key: "1A"}}, "“1A” is not a valid name. Use letters, digits and _, not starting with a digit."},
		{[]sandbox.EnvInput{{Key: "transform_x"}}, "Names starting with TRANSFORM_ are reserved."},
		{[]sandbox.EnvInput{{Key: "A"}, {Key: "A"}}, "A is listed twice."},
		{[]sandbox.EnvInput{{Key: "A", Value: p(strings.Repeat("é", 4097))}}, "The value of A is longer than 4096 characters."},
		{make([]sandbox.EnvInput, 21), "At most 20 variables."},
	} {
		if got := sandbox.EnvError(c.env); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestSecretsAreSealedAndKeptWhenSentWithoutAValue(t *testing.T) {
	seal := func(key string, v []byte) ([]byte, error) { return append([]byte(key+":"), v...), nil }
	open := func(key string, sealed []byte) ([]byte, error) {
		v, ok := strings.CutPrefix(string(sealed), key+":")
		if !ok {
			return nil, errors.New("sealed for another key")
		}
		return []byte(v), nil
	}
	first, err := sandbox.Keep(nil, []sandbox.EnvInput{{Key: "MODE", Value: p("dev")}, {Key: "TOKEN", Value: p("s3"), Secret: true}}, seal)
	if err != nil {
		t.Fatal(err)
	}
	if first[1].Value != "" || string(first[1].Sealed) != "TOKEN:s3" {
		t.Fatalf("not sealed: %+v", first[1])
	}
	// TOKEN sent without a value keeps it; MODE is left out and goes; NEW is a secret with no value: empty.
	second, err := sandbox.Keep(first, []sandbox.EnvInput{{Key: "TOKEN", Secret: true}, {Key: "NEW", Secret: true}}, seal)
	if err != nil {
		t.Fatal(err)
	}
	env, err := sandbox.Environ(second, open)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(env, []string{"TOKEN=s3", "NEW="}) {
		t.Fatalf("%q", env)
	}
	// A secret made plain takes the value sent.
	third, _ := sandbox.Keep(second, []sandbox.EnvInput{{Key: "TOKEN", Value: p("visible")}}, seal)
	if third[0].Secret || third[0].Value != "visible" {
		t.Fatalf("%+v", third[0])
	}
}

func TestRuntimesAndAddresses(t *testing.T) {
	r, err := sandbox.ParseRuntimes(sandbox.DefaultRuntimes)
	if err != nil {
		t.Fatal(err)
	}
	if img, ok := r.Image("ubuntu"); !ok || img != "buildpack-deps:noble" {
		t.Fatalf("%q %v", img, ok)
	}
	for _, bad := range []string{"", "node22", "a=x,a=y", "a=has space"} {
		if _, err := sandbox.ParseRuntimes(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if got := sandbox.MaskURL("https://user:tok@git.example/acme/app"); got != "https://***@git.example/acme/app" {
		t.Fatal(got)
	}
	if got := sandbox.Userinfo("https://user:tok@git.example/acme/app"); got != "user:tok" {
		t.Fatal(got)
	}
	if got := sandbox.MaskURL("https://git.example/acme/app"); got != "https://git.example/acme/app" {
		t.Fatal(got)
	}
}
