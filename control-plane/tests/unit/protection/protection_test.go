package protection_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/protection"
)

func TestPasswordHashes(t *testing.T) {
	h, err := protection.HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := protection.HashPassword("correct horse")
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") || h == h2 {
		t.Fatalf("%q %q", h, h2)
	}
	if !protection.CheckPassword(h, "correct horse") || protection.CheckPassword(h, "correct horsE") || protection.CheckPassword(h, "") {
		t.Fatal("check")
	}
	for _, bad := range []string{"", "plain", "$argon2id$v=19$m=999999999,t=2,p=1$AAAA$AAAA", "$bcrypt$x$y$z$w"} {
		if protection.CheckPassword(bad, "x") {
			t.Fatalf("%q accepted", bad)
		}
	}
	if protection.Tag([]byte(h)) == protection.Tag([]byte(h2)) || len(protection.Tag([]byte(h))) != 12 || protection.Tag(nil) != "" {
		t.Fatal("tags")
	}
}

func TestTokensAreBoundToPurposeHostAndTime(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	k := protection.NewKeys(key)
	now := time.Now()
	tok, err := k.Sign(protection.PurposeCookie, protection.Claims{Host: "preview.example.com", Expires: now.Add(time.Hour).Unix(), Mode: protection.Members, User: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := k.Verify(protection.PurposeCookie, tok, "Preview.Example.com", now); err != nil || c.Mode != protection.Members {
		t.Fatalf("%v %+v", err, c)
	}
	other := make([]byte, 32)
	for _, bad := range []struct {
		name          string
		keys          protection.Keys
		purpose, host string
		at            time.Time
		token         string
	}{
		{"another purpose", k, protection.PurposeLink, "preview.example.com", now, tok},
		{"another host", k, protection.PurposeCookie, "prod.example.com", now, tok},
		{"expired", k, protection.PurposeCookie, "preview.example.com", now.Add(2 * time.Hour), tok},
		{"another key", protection.NewKeys(other), protection.PurposeCookie, "preview.example.com", now, tok},
		{"tampered", k, protection.PurposeCookie, "preview.example.com", now, "x" + tok},
		{"garbage", k, protection.PurposeCookie, "preview.example.com", now, "nonsense"},
	} {
		if _, err := bad.keys.Verify(bad.purpose, bad.token, bad.host, bad.at); err == nil {
			t.Errorf("%s: accepted", bad.name)
		}
	}
	if _, err := (protection.Keys{}).Sign(protection.PurposeCookie, protection.Claims{}); err == nil {
		t.Fatal("signed without a key")
	}
}

// A cookie keeps working only while what admitted it still holds: the mode, the password, the link key.
func TestPoliciesAdmitWhatStillHolds(t *testing.T) {
	p := &protection.Policy{Mode: protection.Password, PasswordTag: "aaa", Links: true, LinkTag: "lll"}
	cases := []struct {
		c    protection.Claims
		want bool
	}{
		{protection.Claims{Mode: protection.Password, Tag: "aaa"}, true},
		{protection.Claims{Mode: protection.Password, Tag: "old"}, false},
		{protection.Claims{Mode: protection.Members, User: uuid.New()}, false},
		{protection.Claims{Mode: "link", Tag: "lll"}, true},
		{protection.Claims{Mode: "link", Tag: "revoked"}, false},
		{protection.Claims{Mode: "other"}, false},
	}
	for _, c := range cases {
		if got := p.Admits(c.c); got != c.want {
			t.Errorf("%+v: %v", c.c, got)
		}
	}
	p.Links = false
	if p.Admits(protection.Claims{Mode: "link", Tag: "lll"}) {
		t.Fatal("links are off")
	}
	m := &protection.Policy{Mode: protection.Members}
	if !m.Admits(protection.Claims{Mode: protection.Members, User: uuid.New()}) || m.Admits(protection.Claims{Mode: protection.Members}) {
		t.Fatal("members")
	}
}

func TestReturnPathsStayOnTheHost(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b?c=d": "/a/b?c=d", "": "/", "https://evil.example/": "/", "//evil.example": "/", "/\\evil": "/", "/a\r\nb": "/", "x": "/",
	} {
		if got := protection.SafeBack(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
