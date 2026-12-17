// Package agentgw is the host-agent gateway: the gRPC server agents dial, and
// the durable command outbox other parts of the control plane use to drive them.
//
// Agents connect over mutual TLS with a certificate this control plane issued
// (see internal/pki). A connection is accepted only if the certificate's CN
// matches the agent id in its Hello, the host is enrolled and enabled, and the
// certificate is the one the host is pinned to.
//
// Commands are rows in agent_commands. Submit stores one and wakes the replica
// holding the host's session; commands survive disconnects and are redelivered
// on reconnect. A command the agent had accepted when its stream broke is
// marked interrupted, because the agent cancels whatever it was running when a
// session ends: nothing here guesses whether the work finished.
//
// Several control-plane replicas can run at once. Each host's session lives on
// exactly one; the others reach it through the peer API (peer.go).
package agentgw
