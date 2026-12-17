package deploy_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/deploy"
)

func host(name string, mut ...func(*deploy.Candidate)) deploy.Candidate {
	c := deploy.Candidate{ID: uuid.New(), Name: name, Online: true, Labels: map[string]string{}}
	for _, m := range mut {
		m(&c)
	}
	return c
}

func capacity(cpus float64, memMiB int64) func(*deploy.Candidate) {
	return func(c *deploy.Candidate) { c.CPUs, c.Memory = cpus, memMiB<<20 }
}

func reserved(cpu float64, memMiB int64, apps int) func(*deploy.Candidate) {
	return func(c *deploy.Candidate) { c.ReservedCPU, c.ReservedMemory, c.Apps = cpu, memMiB<<20, apps }
}

func label(k, v string) func(*deploy.Candidate) {
	return func(c *deploy.Candidate) { c.Labels[k] = v }
}

func need(cpu float64, memMiB int64) deploy.Need { return deploy.Need{CPU: cpu, Memory: memMiB << 20} }

func TestPlacementPicksTheLeastLoadedHost(t *testing.T) {
	cands := []deploy.Candidate{
		host("busy", capacity(4, 8192), reserved(3, 6000, 5)),
		host("idle", capacity(4, 8192), reserved(0.5, 512, 1)),
		host("middling", capacity(4, 8192), reserved(2, 3000, 3)),
	}
	got, err := deploy.Place(cands, nil, need(0.5, 256))
	if err != nil || got.Name != "idle" {
		t.Fatalf("%v %v", got.Name, err)
	}
}

func TestPlacementUsesTheMoreLoadedDimension(t *testing.T) {
	cands := []deploy.Candidate{
		host("cpu-heavy", capacity(4, 65536), reserved(3.5, 1024, 2)),
		host("mem-heavy", capacity(64, 8192), reserved(1, 7000, 2)),
		host("balanced", capacity(8, 16384), reserved(4, 8192, 2)),
	}
	got, err := deploy.Place(cands, nil, need(0.25, 256))
	if err != nil || got.Name != "balanced" && got.Name != "cpu-heavy" && got.Name != "mem-heavy" {
		t.Fatal(err)
	}
	// balanced is at 50% on both, cpu-heavy at ~94% CPU, mem-heavy at ~87% memory.
	if got.Name != "balanced" {
		t.Fatalf("chose %s: utilization is the larger of the two dimensions", got.Name)
	}
}

func TestPlacementSkipsOfflineHostsAndHostsWithoutRoom(t *testing.T) {
	cands := []deploy.Candidate{
		host("off", func(c *deploy.Candidate) { c.Online = false }, capacity(8, 16384)),
		host("full-cpu", capacity(2, 16384), reserved(1.9, 100, 1)),
		host("full-mem", capacity(8, 1024), reserved(0.1, 900, 1)),
		host("ok", capacity(2, 4096), reserved(1, 1024, 1)),
	}
	got, err := deploy.Place(cands, nil, need(0.5, 256))
	if err != nil || got.Name != "ok" {
		t.Fatalf("%v %v", got.Name, err)
	}

	_, err = deploy.Place(cands[:3], nil, need(0.5, 256))
	var nh *deploy.NoHostError
	if !errors.As(err, &nh) {
		t.Fatalf("%v", err)
	}
	msg := err.Error()
	for _, want := range []string{"off is offline", "full-cpu has no CPU left", "full-mem has no memory left"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the explanation lacks %q: %s", want, msg)
		}
	}
}

func TestMemoryIsNeverFullyPromised(t *testing.T) {
	// 10% of a host's memory is kept for the host itself.
	h := host("h", capacity(8, 1000), reserved(0, 700, 1))
	if _, err := deploy.Place([]deploy.Candidate{h}, nil, need(0.1, 200)); err != nil {
		t.Fatalf("900 of 1000 MiB is the limit, and fits exactly: %v", err)
	}
	if _, err := deploy.Place([]deploy.Candidate{h}, nil, need(0.1, 201)); err == nil {
		t.Fatal("promised more than 90% of the memory")
	}
}

func TestLabelsMustAllMatch(t *testing.T) {
	cands := []deploy.Candidate{
		host("a", label("pool", "prod"), capacity(4, 4096)),
		host("b", label("pool", "prod"), label("zone", "eu"), capacity(4, 4096), reserved(2, 2048, 3)),
		host("c", label("zone", "eu"), capacity(4, 4096)),
	}
	got, err := deploy.Place(cands, map[string]string{"pool": "prod", "zone": "eu"}, need(0.25, 128))
	if err != nil || got.Name != "b" {
		t.Fatalf("%v %v", got.Name, err)
	}
	if _, err := deploy.Place(cands, map[string]string{"pool": "gpu"}, need(0.25, 128)); err == nil ||
		!strings.Contains(err.Error(), "does not match the environment's host labels") {
		t.Fatalf("%v", err)
	}
}

func TestARunningServiceStaysWhereItIsAndReplacesItself(t *testing.T) {
	own := need(1, 512)
	stay := host("stay", capacity(2, 2048), reserved(1.5, 1800, 4), func(c *deploy.Candidate) { c.Sticky, c.Own = true, deploy.Need{CPU: own.CPU, Memory: own.Memory} })
	idle := host("idle", capacity(8, 16384), reserved(0.1, 100, 1))
	// 1.5 - 1 + 1 = 1.5 CPU and 1800 - 512 + 512 = 1800 MiB: its own reservation is replaced, not added.
	got, err := deploy.Place([]deploy.Candidate{idle, stay}, nil, own)
	if err != nil || got.Name != "stay" {
		t.Fatalf("%v %v", got.Name, err)
	}
	// If the new version needs more than the host has even after giving back its own share, it moves.
	got, err = deploy.Place([]deploy.Candidate{idle, stay}, nil, need(1.6, 512))
	if err != nil || got.Name != "idle" {
		t.Fatalf("%v %v", got.Name, err)
	}
}

func TestUnknownCapacityIsNotEnforcedButIsLastResort(t *testing.T) {
	known := host("known", capacity(4, 4096), reserved(3.9, 3500, 9))
	unknown := host("unknown", reserved(0, 0, 0))
	got, err := deploy.Place([]deploy.Candidate{known, unknown}, nil, need(0.1, 64))
	if err != nil || got.Name != "known" {
		t.Fatalf("a host with known room is preferred: %s %v", got.Name, err)
	}
	got, err = deploy.Place([]deploy.Candidate{unknown}, nil, need(64, 1<<20))
	if err != nil || got.Name != "unknown" {
		t.Fatalf("with nothing known there is nothing to refuse on: %v", err)
	}
}

func TestTiesAreBrokenDeterministically(t *testing.T) {
	cands := []deploy.Candidate{
		host("b", capacity(4, 4096), reserved(1, 1024, 2)),
		host("a", capacity(4, 4096), reserved(1, 1024, 2)),
		host("c", capacity(4, 4096), reserved(1, 1024, 1)),
	}
	for range 20 {
		got, _ := deploy.Place(cands, nil, need(0.25, 64))
		if got.Name != "c" {
			t.Fatalf("fewest apps wins a tie, got %s", got.Name)
		}
	}
	cands[2].Apps = 2
	got, _ := deploy.Place(cands, nil, need(0.25, 64))
	if got.Name != "a" {
		t.Fatalf("then the name: %s", got.Name)
	}
}

func TestNoHostsAtAll(t *testing.T) {
	_, err := deploy.Place(nil, nil, need(1, 1))
	if err == nil || !strings.Contains(err.Error(), "no hosts are enrolled") {
		t.Fatalf("%v", err)
	}
}

func caps(c ...string) func(*deploy.Candidate) {
	return func(h *deploy.Candidate) { h.Capabilities = c }
}

func needing(n deploy.Need, c ...string) deploy.Need { n.Capabilities = c; return n }

func TestAServiceIsOnlyPlacedOnHostsThatHaveWhatItNeeds(t *testing.T) {
	cands := []deploy.Candidate{
		// The idle host is an older agent: it would win on load, but cannot run the service.
		host("old-agent", capacity(8, 16384), caps("metrics")),
		host("new-busy", capacity(8, 16384), reserved(4, 8000, 3), caps("metrics", "exec", "volumes")),
		host("new-idle-but-no-volumes", capacity(8, 16384), caps("metrics", "exec")),
	}
	got, err := deploy.Place(cands, nil, needing(need(0.5, 256), "exec", "volumes"))
	if err != nil || got.Name != "new-busy" {
		t.Fatalf("%v %v", got.Name, err)
	}
	// Without a requirement, placement is unchanged and the idle old agent is fine.
	got, err = deploy.Place(cands, nil, need(0.5, 256))
	if err != nil || got.Name == "new-busy" {
		t.Fatalf("a service that needs nothing should go to the least loaded host, got %v %v", got.Name, err)
	}
}

func TestPlacementSaysWhichCapabilityIsMissing(t *testing.T) {
	cands := []deploy.Candidate{
		host("a", capacity(4, 4096), caps()),
		host("b", capacity(4, 4096), caps("exec")),
	}
	_, err := deploy.Place(cands, nil, needing(need(0.5, 256), "exec", "volumes"))
	var nh *deploy.NoHostError
	if !errors.As(err, &nh) {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"a lacks the capabilities this service needs: exec, volumes", "b lacks the capabilities this service needs: volumes"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %s", want, err)
		}
	}
	// A host that does not advertise anything at all has none.
	if _, err := deploy.Place([]deploy.Candidate{host("bare", capacity(4, 4096))}, nil, needing(need(0.5, 256), "exec")); err == nil {
		t.Error("a host with no advertised capabilities was used")
	}
}
