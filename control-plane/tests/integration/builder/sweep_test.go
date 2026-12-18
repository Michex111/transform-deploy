package builder_test

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/tests/support"
)

func TestSweepRemovesOnlyAbandonedBuilders(t *testing.T) {
	e := newEnv(t, nil)
	old := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	fresh := strconv.FormatInt(time.Now().Unix(), 10)
	mk := func(name, net, started string) (string, string) {
		id := uuid.NewString()
		cname := "cp-it-sweep-" + name + "-" + id[:6]
		dockerCLI(t, "run", "-d", "--name", cname, "--label", "cp-it=true", "--label", build.LabelBuild+"=true", "--label", build.LabelNet+"="+net,
			"--label", build.LabelBuildID+"="+id, "--label", build.LabelStarted+"="+started, "busybox:latest", "sleep", "600")
		return cname, id
	}
	orphan, _ := mk("orphan", e.net, old)
	alive, aliveID := mk("alive", e.net, old)
	young, _ := mk("young", e.net, fresh)
	foreign, _ := mk("foreign", "some-other-network", old)
	t.Cleanup(func() {
		for _, n := range []string{orphan, alive, young, foreign} {
			dockerCLI(t, "rm", "-f", n)
		}
	})

	n, err := e.b.Sweep(context.Background(), 2*time.Minute, func(_ context.Context, ids []string) (map[string]bool, error) {
		return map[string]bool{aliveID: true}, nil
	})
	if err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	running := dockerCLI(t, "ps", "-a", "--format", "{{.Names}}")
	if strings.Contains(running, orphan) {
		t.Fatal("an abandoned builder was not removed")
	}
	for name, c := range map[string]string{"a builder whose build is live": alive, "a builder that is still starting": young, "a builder of another network": foreign} {
		if !strings.Contains(running, c) {
			t.Errorf("%s was removed", name)
		}
	}
}

func TestANetworkTheControlPlaneDidNotMakeIsNotAdopted(t *testing.T) {
	support.RequireDocker(t)
	mkBuilder := func(net string) *build.DockerBuilder {
		b, err := build.NewDockerBuilder(build.DockerConfig{Image: "moby/buildkit:v0.35.2-rootless", Network: net, NamePrefix: "cp-it-build"}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		return b
	}
	plain := "cp-it-bnet-plain-" + uuid.NewString()[:6]
	dockerCLI(t, "network", "create", "--label", "cp-it=true", plain)
	t.Cleanup(func() { dockerCLI(t, "network", "rm", plain) })
	err := mkBuilder(plain).Preflight(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not made by the control plane") {
		t.Fatalf("an unlabeled network was adopted: %v", err)
	}

	open := "cp-it-bnet-open-" + uuid.NewString()[:6]
	dockerCLI(t, "network", "create", "--label", build.LabelBuild+"=true", "--label", "cp-it=true", open)
	t.Cleanup(func() { dockerCLI(t, "network", "rm", open) })
	err = mkBuilder(open).Preflight(context.Background())
	if err == nil || !strings.Contains(err.Error(), "traffic between builders") {
		t.Fatalf("a network that lets builders talk to each other was adopted: %v", err)
	}

	internal := "cp-it-bnet-int-" + uuid.NewString()[:6]
	dockerCLI(t, "network", "create", "--internal", "--label", build.LabelBuild+"=true", "--label", "cp-it=true",
		"-o", "com.docker.network.bridge.enable_icc=false", internal)
	t.Cleanup(func() { dockerCLI(t, "network", "rm", internal) })
	err = mkBuilder(internal).Preflight(context.Background())
	if err == nil || !strings.Contains(err.Error(), "internal") {
		t.Fatalf("an internal network (no way out) was adopted: %v", err)
	}
}

// runningBuilder starts a build that sleeps and returns the name of its runner container once it is running.
func runningBuilder(t *testing.T, e *env) (name string, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN sleep 120\n"})
	}()
	stop = func() { cancel(); <-done }
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if left := leftovers(t, e.net); len(left) > 0 {
			// Wait until the builder answers and a step runs; the short-lived network helper is gone by then.
			time.Sleep(8 * time.Second)
			if name := dockerCLI(t, "ps", "--filter", "label="+build.LabelNet+"="+e.net, "--filter", "label="+build.LabelBuildID, "--format", "{{.Names}}"); name != "" {
				return strings.Fields(name)[0], stop
			}
		}
	}
	stop()
	t.Fatal("no builder container appeared")
	return "", nil
}

// The janitor finds a builder by its labels, so the builder each sandbox starts must carry them: a running
// build whose control plane has forgotten it (no live build row) is removed, and the build ends.
func TestARunningBuilderIsFoundAndRemovedByTheJanitor(t *testing.T) {
	needHub(t)
	e := newEnv(t, nil)
	name, stop := runningBuilder(t, e)
	defer stop()
	got := dockerCLI(t, "inspect", "-f", "{{index .Config.Labels \""+build.LabelBuild+"\"}} {{index .Config.Labels \""+build.LabelNet+"\"}} {{index .Config.Labels \""+build.LabelBuildID+"\"}} {{index .Config.Labels \""+build.LabelStarted+"\"}}", name)
	if f := strings.Fields(got); len(f) != 4 || f[0] != "true" || f[1] != e.net {
		t.Fatalf("labels: %q", got)
	}
	n, err := e.b.Sweep(context.Background(), 0, func(context.Context, []string) (map[string]bool, error) { return map[string]bool{}, nil })
	if err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("still there: %v", left)
	}
}
