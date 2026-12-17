// Package registry_test checks the control plane's registry tokens against the
// stock registry:3 server and its object storage against an S3-compatible
// server. DOCKER_TESTS=1 needed.
package registry_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

func TestTheRealRegistryTrustsOnlyOurTokens(t *testing.T) {
	rig := support.RealRegistry(t)
	cl := rig.Client()
	ctx := context.Background()
	orgA, orgB, svc := uuid.New(), uuid.New(), uuid.New()
	repoA, repoB := registry.RepoName(orgA, svc), registry.RepoName(orgB, svc)
	pushA := rig.Ticket(t, registry.PushGrants(orgA), time.Minute)

	img, err := random.Image(2048, 2)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := img.Digest()
	got, err := cl.Push(ctx, pushA, repoA, "b-1", img)
	if err != nil || got != want.String() {
		t.Fatalf("push: %q %v", got, err)
	}

	// Pull: a pull ticket for exactly this service works, in both tag and digest form.
	pull := rig.Ticket(t, registry.PullGrants(orgA, svc), time.Minute)
	for _, ref := range []string{want.String(), "b-1"} {
		pulled, err := cl.Image(ctx, pull, repoA, ref)
		if err != nil {
			t.Fatalf("pull %s: %v", ref, err)
		}
		if d, _ := pulled.Digest(); d != want {
			t.Fatalf("pulled %s", d)
		}
		if _, err := pulled.Layers(); err != nil {
			t.Fatal(err)
		}
	}

	denied := map[string]func() error{
		"anonymous pull": func() error { _, err := cl.Image(ctx, "", repoA, want.String()); return err },
		"another organization's pull ticket": func() error {
			_, err := cl.Image(ctx, rig.Ticket(t, registry.PullGrants(orgB, svc), time.Minute), repoA, want.String())
			return err
		},
		"another service's pull ticket": func() error {
			_, err := cl.Image(ctx, rig.Ticket(t, registry.PullGrants(orgA, uuid.New()), time.Minute), repoA, want.String())
			return err
		},
		"a pull ticket used to push": func() error { _, err := cl.Push(ctx, pull, repoA, "evil", img); return err },
		"a push ticket for organization A pushing into organization B": func() error {
			_, err := cl.Push(ctx, pushA, repoB, "b-1", img)
			return err
		},
		"an expired ticket": func() error {
			tk, _ := rig.Tickets.Mint("old", registry.PushGrants(orgA), time.Minute, time.Now().Add(-time.Hour))
			_, err := cl.Push(ctx, tk, repoA, "late", img)
			return err
		},
		"a ticket signed with another secret": func() error {
			tk, _ := (registry.Tickets{Secret: []byte("another-secret-another-secret-123")}).Mint("x", registry.PushGrants(orgA), time.Minute, time.Now())
			_, err := cl.Push(ctx, tk, repoA, "forged", img)
			return err
		},
		"a plain password": func() error { _, err := cl.Push(ctx, "hunter2", repoA, "guess", img); return err },
	}
	for name, f := range denied {
		if err := f(); err == nil {
			t.Errorf("%s was allowed", name)
		}
	}
	// Nothing sneaked in under the denied tags.
	for _, tag := range []string{"evil", "late", "forged", "guess"} {
		if _, err := cl.Image(ctx, pull, repoA, tag); err == nil {
			t.Errorf("tag %s exists", tag)
		}
	}
	if _, err := cl.Image(ctx, rig.Ticket(t, registry.PullGrants(orgB, svc), time.Minute), repoB, "b-1"); err == nil {
		t.Error("organization B's repository received an image")
	}

	// A token signed by a different key is rejected by the registry itself.
	other := support.MemRegistry(t) // a different signing key
	forged, err := other.Key.Issue(rig.Issuer, rig.Service, "evil", []registry.Access{{Type: "repository", Name: repoA, Actions: []string{"pull", "push"}}}, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+rig.Addr+"/v2/"+repoA+"/tags/list", nil)
	req.Header.Set("Authorization", "Bearer "+forged)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the registry accepted a token from another key: %d", res.StatusCode)
	}
}

func TestObjectStorageOnS3(t *testing.T) {
	s3 := support.S3Mock(t)
	ctx := context.Background()

	key := "artifacts/org/svc/" + strings.Repeat("a", 64) + ".tar.gz"
	if err := s3.Put(ctx, key, strings.NewReader("site bytes"), 0); err != nil {
		t.Fatal(err)
	}
	rc, err := s3.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "site bytes" {
		t.Fatalf("%q", got)
	}
	if _, err := s3.Get(ctx, "artifacts/none"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("missing object: %v", err)
	}

	// A presigned URL lets a host download without credentials, and only that object.
	u, err := s3.PresignGet(ctx, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(u) //nolint:gosec,noctx // a URL this test just made
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !bytes.Equal(body, []byte("site bytes")) {
		t.Fatalf("presigned download: %d %q", res.StatusCode, body)
	}
	if res, err := http.Get(strings.Replace(u, "artifacts/org/svc", "artifacts/org/other", 1)); err == nil { //nolint:gosec,noctx // a URL this test just made
		_ = res.Body.Close()
		if res.StatusCode == 200 {
			t.Fatal("a presigned URL worked for another key")
		}
	}

	if err := s3.Put(ctx, "big/object", bytes.NewReader(make([]byte, 5000)), 1000); !errors.Is(err, blob.ErrTooLarge) {
		t.Fatalf("a limit must stop the upload: %v", err)
	}
	if _, err := s3.Get(ctx, "big/object"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatal("an over-limit upload left an object")
	}
	for _, bad := range []string{"../x", "/abs", "a//b"} {
		if err := s3.Put(ctx, bad, strings.NewReader("x"), 0); err == nil {
			t.Errorf("accepted key %q", bad)
		}
	}
	if err := s3.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s3.Get(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatal("not deleted")
	}
}
