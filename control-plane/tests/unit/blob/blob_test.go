package blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/blob"
)

func TestFSStoresAndReturnsObjects(t *testing.T) {
	ctx := context.Background()
	s, err := blob.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "logs/org/b1.ndjson", strings.NewReader("hello"), 0); err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(ctx, "logs/org/b1.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "hello" {
		t.Fatalf("%q", got)
	}
	if err := s.Put(ctx, "logs/org/b1.ndjson", strings.NewReader("replaced"), 0); err != nil {
		t.Fatal(err)
	}
	rc, _ = s.Get(ctx, "logs/org/b1.ndjson")
	got, _ = io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "replaced" {
		t.Fatalf("%q", got)
	}
	if _, err := s.Get(ctx, "logs/nothing"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("missing object: %v", err)
	}
	if _, err := s.PresignGet(ctx, "a", time.Minute); !errors.Is(err, blob.ErrNoPresign) {
		t.Fatalf("%v", err)
	}
	if err := s.Delete(ctx, "logs/org/b1.ndjson"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "logs/org/b1.ndjson"); err != nil {
		t.Fatalf("deleting a missing object is not an error: %v", err)
	}
}

func TestFSRefusesKeysThatEscape(t *testing.T) {
	root := t.TempDir()
	s, _ := blob.NewFS(filepath.Join(root, "store"))
	for _, key := range []string{"../escape", "a/../../escape", "/abs/path", "a//b", "", ".hidden", "a/.b/c", "a\\b", "a/b/", strings.Repeat("a", 600), "a\x00b"} {
		if err := s.Put(context.Background(), key, strings.NewReader("x"), 0); err == nil {
			t.Errorf("accepted key %q", key)
		}
		if _, err := s.Get(context.Background(), key); err == nil {
			t.Errorf("read key %q", key)
		}
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatalf("something was written outside the store: %v", entries)
	}
}

func TestFSLimitStoresNothingWhenExceeded(t *testing.T) {
	dir := t.TempDir()
	s, _ := blob.NewFS(dir)
	err := s.Put(context.Background(), "big/object", bytes.NewReader(make([]byte, 1000)), 999)
	if !errors.Is(err, blob.ErrTooLarge) {
		t.Fatalf("%v", err)
	}
	if _, err := s.Get(context.Background(), "big/object"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatal("a partial object was left behind")
	}
	if err := s.Put(context.Background(), "big/object", bytes.NewReader(make([]byte, 999)), 999); err != nil {
		t.Fatalf("exactly at the limit: %v", err)
	}
	// No temporary files linger.
	var leftovers []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if strings.HasPrefix(d.Name(), ".put-") {
			leftovers = append(leftovers, p)
		}
		return nil
	})
	if len(leftovers) != 0 {
		t.Fatalf("%v", leftovers)
	}
}

func TestFSConcurrentWritersNeverShowAPartialObject(t *testing.T) {
	ctx := context.Background()
	s, _ := blob.NewFS(t.TempDir())
	a, b := strings.Repeat("a", 1<<20), strings.Repeat("b", 1<<20)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := a
			if i%2 == 1 {
				v = b
			}
			_ = s.Put(ctx, "k/obj", strings.NewReader(v), 0)
		}()
	}
	for range 50 {
		if rc, err := s.Get(ctx, "k/obj"); err == nil {
			got, _ := io.ReadAll(rc)
			_ = rc.Close()
			if len(got) != 1<<20 || (got[0] != 'a' && got[0] != 'b') || strings.Count(string(got), string(got[0])) != len(got) {
				t.Fatal("read a torn object")
			}
		}
	}
	wg.Wait()
}
