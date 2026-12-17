package gen_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	deployerv1 "transform-deploy/control-plane/gen/deployer/v1"
)

// The generated code must round-trip the messages the Rust agent sends, and
// service descriptors must match what the agent dials.
func TestAgentHelloRoundTrip(t *testing.T) {
	in := &deployerv1.AgentMessage{
		Payload: &deployerv1.AgentMessage_Hello{Hello: &deployerv1.Hello{
			AgentId:      "host-1",
			AgentVersion: "0.1.0",
			Capabilities: []string{"container", "logs", "static_site", "metrics"},
			Apps:         []*deployerv1.ManagedApp{{App: "web", State: "running"}},
		}},
	}
	raw, err := proto.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out deployerv1.AgentMessage
	if err := proto.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.GetHello().GetAgentId(); got != "host-1" {
		t.Fatalf("agent id = %q", got)
	}
	if !proto.Equal(in, &out) {
		t.Fatalf("round trip changed the message")
	}
}

func TestControlPlaneServiceName(t *testing.T) {
	if deployerv1.ControlPlane_Session_FullMethodName != "/deployer.v1.ControlPlane/Session" {
		t.Fatalf("method = %q", deployerv1.ControlPlane_Session_FullMethodName)
	}
}
