package agentgw_test

import (
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/agentgw"
)

func TestAnInstancesAppNameRoundTripsAndTheFirstKeepsTheOldName(t *testing.T) {
	id := uuid.MustParse("0a1b2c3d-4e5f-6789-abcd-ef0123456789")
	if got := agentgw.AppName(id); got != "s-0a1b2c3d4e5f" || got != agentgw.InstanceApp(id, 0) {
		t.Fatalf("the first instance must keep the name containers had before instances: %q", got)
	}
	if got := agentgw.InstanceApp(id, 3); got != "s-0a1b2c3d4e5f-3" {
		t.Fatalf("%q", got)
	}
	for _, n := range []int{0, 1, 2, 9, 10, 99, 100, agentgw.MaxInstanceIndex} {
		prefix, inst, ok := agentgw.ParseApp(agentgw.InstanceApp(id, n))
		if !ok || prefix != "0a1b2c3d4e5f" || inst != n {
			t.Errorf("%d: %q %d %v", n, prefix, inst, ok)
		}
	}
	// A name has one spelling: anything else is not ours.
	for _, bad := range []string{
		"", "nginx", "s-0a1b2c3d4e5", "s-0a1b2c3d4e5fa", "s-0A1B2C3D4E5F", "s-0a1b2c3d4e5f-0", "s-0a1b2c3d4e5f-01", "s-0a1b2c3d4e5f-",
		"s-0a1b2c3d4e5f-1000", "s-0a1b2c3d4e5f--1", "s-0a1b2c3d4e5f-1-2", "s-0a1b2c3d4e5f-x", "xs-0a1b2c3d4e5f", "s-0a1b2c3d4e5f-1\n",
	} {
		if prefix, inst, ok := agentgw.ParseApp(bad); ok {
			t.Errorf("%q was taken for an app of ours: %q %d", bad, prefix, inst)
		}
	}
}

func TestADiskHasOneNameAnAgentWouldMake(t *testing.T) {
	id := uuid.MustParse("0a1b2c3d-4e5f-6789-abcd-ef0123456789")
	if got := agentgw.VolumeName(id); got != "transform-vol-0a1b2c3d4e5f6789abcdef0123456789" {
		t.Fatalf("%q", got)
	}
	if agentgw.VolumeName(id) == agentgw.VolumeName(uuid.New()) {
		t.Fatal("two services share a disk")
	}
}
