package agentgw

import "github.com/prometheus/client_golang/prometheus"

type gwMetrics struct {
	connected prometheus.Gauge
	submitted *prometheus.CounterVec
	finished  *prometheus.CounterVec
	messages  *prometheus.CounterVec
}

func newMetrics() *gwMetrics {
	return &gwMetrics{
		connected: prometheus.NewGauge(prometheus.GaugeOpts{Name: "cp_agents_connected", Help: "Agent sessions held by this replica."}),
		submitted: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_agent_commands_submitted_total", Help: "Commands put in the outbox, by kind."}, []string{"kind"}),
		finished:  prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_agent_commands_finished_total", Help: "Commands that reached a final state, by kind and state."}, []string{"kind", "state"}),
		messages:  prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_agent_messages_total", Help: "Messages received from agents, by type."}, []string{"type"}),
	}
}

// Register adds the gateway's metrics to a registry.
func (g *Gateway) Register(r prometheus.Registerer) {
	r.MustRegister(g.metrics.connected, g.metrics.submitted, g.metrics.finished, g.metrics.messages)
}
