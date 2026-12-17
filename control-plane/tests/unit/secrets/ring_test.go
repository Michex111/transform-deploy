package secrets_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/internal/secrets"
)

func key(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(rune(b)), 32)))
}

func TestRingParsing(t *testing.T) {
	r, err := secrets.ParseRing("new:" + key('a') + ", old:" + key('b'))
	if err != nil || r.Active() != "new" {
		t.Fatalf("%v %v", r, err)
	}
	if r, err = secrets.ParseRing(key('c')); err != nil || r.Active() != "k1" {
		t.Fatalf("a bare key is accepted as k1: %v", err)
	}
	for name, spec := range map[string]string{
		"empty":       "",
		"blank":       "  ,  ",
		"short":       "a:" + base64.StdEncoding.EncodeToString([]byte("too short")),
		"not base64":  "a:!!!!",
		"bad id":      "bad id:" + key('a'),
		"duplicate":   "a:" + key('a') + ",a:" + key('b'),
		"leading dot": ".a:" + key('a'),
	} {
		if _, err := secrets.ParseRing(spec); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := secrets.ParseRing(""); !errors.Is(err, secrets.ErrUnavailable) {
		t.Fatal("an empty ring means secrets are unavailable")
	}
}

func TestGeneratedKeysAreUsable(t *testing.T) {
	k, err := secrets.GenerateKey("prod-2026")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := secrets.ParseRing(k); err != nil || r.Active() != "prod-2026" {
		t.Fatalf("%v", err)
	}
	k2, _ := secrets.GenerateKey("prod-2026")
	if k == k2 {
		t.Fatal("two generated keys are equal")
	}
	if _, err := secrets.GenerateKey("no spaces"); err == nil {
		t.Fatal("a bad id was accepted")
	}
}

func TestKeygenCommand(t *testing.T) {
	var out, errOut strings.Builder
	if code := cpadmin.Secrets(context.Background(), []string{"keygen", "--id", "2026-q1"}, func(string) string { return "" }, &out, &errOut); code != 0 {
		t.Fatalf("%d %s", code, errOut.String())
	}
	if r, err := secrets.ParseRing(strings.TrimSpace(out.String())); err != nil || r.Active() != "2026-q1" {
		t.Fatalf("%q %v", out.String(), err)
	}
	if code := cpadmin.Secrets(context.Background(), []string{"keygen", "--id", "bad id"}, func(string) string { return "" }, &out, &errOut); code != 2 {
		t.Fatal(code)
	}
	for _, args := range [][]string{nil, {"nope"}} {
		if code := cpadmin.Secrets(context.Background(), args, func(string) string { return "" }, &out, &errOut); code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}
	// rewrap says what is wrong with its configuration instead of connecting to nothing.
	errOut.Reset()
	if code := cpadmin.Secrets(context.Background(), []string{"rewrap"}, func(string) string { return "" }, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "CP_SECRETS_KEYS") {
		t.Fatalf("%d %s", code, errOut.String())
	}
}
