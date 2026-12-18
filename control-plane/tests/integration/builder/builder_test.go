// Package builder_test runs the builders against the real BuildKit. It needs
// DOCKER_TESTS=1, and the tests that start from a public base image also need to
// reach Docker Hub (they skip when it is unreachable). Everything it creates is
// named cp-it-* and removed afterwards.
//
// The same suite runs against both sandboxes. BUILD_SANDBOX=docker (the default)
// tests the Docker builder; BUILD_SANDBOX=firecracker, with FIRECRACKER_TESTS=1
// and the runner image from `make microvm-image`, tests the microVM builder
// (`make test-builders` runs both).
package builder_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/tests/support"
)

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) Line(stream, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, stream+" "+line)
}

func (l *logSink) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func dockerCLI(t testing.TB, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), "docker", args...).CombinedOutput() //nolint:gosec // test helper with fixed arguments
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// leftovers lists containers this test's builder left behind.
func leftovers(t testing.TB, net string) []string {
	t.Helper()
	out := dockerCLI(t, "ps", "-a", "--filter", "label="+build.LabelNet+"="+net, "--format", "{{.Names}}")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

type env struct {
	t   *testing.T
	b   build.Sandbox
	net string
	// vm is true when the sandbox under test is a microVM.
	vm bool
}

// vmImage is the runner image the microVM tests use.
func vmImage() string {
	if v := os.Getenv("VM_IMAGE"); v != "" {
		return v
	}
	return "transform-vmrunner:dev"
}

func newEnv(t *testing.T, tweak func(*build.Limits)) *env {
	t.Helper()
	support.RequireDocker(t)
	net := "cp-it-bnet-" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	lim := build.Limits{CPUs: 1, MemoryBytes: 1 << 30, DiskBytes: 256 << 20, PIDs: 256, Timeout: 3 * time.Minute, MaxArtifactBytes: 64 << 20}
	if tweak != nil {
		tweak(&lim)
	}
	var b build.Sandbox
	var err error
	vm := os.Getenv("BUILD_SANDBOX") == "firecracker"
	if vm {
		if os.Getenv("FIRECRACKER_TESTS") != "1" {
			t.Skip("set FIRECRACKER_TESTS=1 (and build the runner image with `make microvm-image`) to test the microVM builder")
		}
		b, err = build.NewFirecrackerBuilder(build.FirecrackerConfig{DockerConfig: build.DockerConfig{
			Image: vmImage(), Network: net, NamePrefix: "cp-it-build", Limits: lim, ExtraLabels: map[string]string{"cp-it": "true"},
		}}, slog.New(slog.DiscardHandler))
	} else {
		b, err = build.NewDockerBuilder(build.DockerConfig{
			Image: "moby/buildkit:v0.35.2-rootless", Network: net, NamePrefix: "cp-it-build", Limits: lim,
			ExtraLabels: map[string]string{"cp-it": "true"},
		}, slog.New(slog.DiscardHandler))
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := b.Preflight(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if left := leftovers(t, net); len(left) > 0 {
			for _, n := range left {
				dockerCLI(t, "rm", "-f", n)
			}
			t.Errorf("builder containers were left behind: %v", left)
		}
		// Docker finishes detaching a removed container's endpoint a moment later.
		for range 20 {
			if exec.CommandContext(context.Background(), "docker", "network", "rm", net).Run() == nil { //nolint:gosec // fixed arguments
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		_ = b.Close()
	})
	return &env{t: t, b: b, net: net, vm: vm}
}

// needHub skips a test that pulls a public base image when Docker Hub is out of reach.
func needHub(t *testing.T) {
	t.Helper()
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(context.Background(), "tcp", "registry-1.docker.io:443")
	if err != nil {
		t.Skipf("Docker Hub is unreachable: %v", err)
	}
	_ = c.Close()
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func container(context, dockerfile string) build.Spec {
	return build.Spec{V: 1, Type: "container", Context: context, Dockerfile: dockerfile, Args: map[string]string{}}
}

// build runs one build of files and returns the output path and the log.
func (e *env) build(ctx context.Context, spec build.Spec, files map[string]string) (string, *logSink, error) {
	e.t.Helper()
	src := e.t.TempDir()
	write(e.t, src, files)
	out := filepath.Join(e.t.TempDir(), "out.tar")
	log := &logSink{}
	err := e.b.Build(ctx, build.Request{ID: uuid.NewString(), SrcDir: src, Spec: spec, OutPath: out, Log: log})
	return out, log, err
}

// imageFiles unpacks an exported image and returns its filesystem as path -> content.
func imageFiles(t *testing.T, outTar string) map[string]string {
	t.Helper()
	f, err := os.Open(outTar) //nolint:gosec // a path the test made
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dir := t.TempDir()
	if err := build.ExtractOCI(f, dir, 1<<30); err != nil {
		t.Fatal(err)
	}
	img, err := build.LoadImage(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(mutate.Extract(img))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			var b bytes.Buffer
			_, _ = io.Copy(&b, tr)
			files[h.Name] = b.String()
		}
	}
}

func isUser(err error, failure string) bool {
	ue, ok := build.AsUserError(err)
	return ok && ue.Failure == failure
}

func errorsIs(err, target error) bool { return errors.Is(err, target) }
