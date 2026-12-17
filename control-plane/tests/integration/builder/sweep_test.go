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
